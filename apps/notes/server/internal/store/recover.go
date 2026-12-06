package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/aggregat4/a4s/apps/notes/server/internal/registry"
	"github.com/aggregat4/a4s/apps/notes/server/internal/rga"
)

// ErrGenerationMismatch says that the user's data is of another generation
// than the device thinks: the server was restored from a backup again.
var ErrGenerationMismatch = errors.New("store: another generation")

// ErrInvalidState says that a state to recover from does not load.
var ErrInvalidState = errors.New("store: invalid state")

// RecoveredNote is a device's state of one note.
type RecoveredNote struct {
	NoteID string
	State  rga.State
	// ModifiedAt is when the device says the note's text last changed; it
	// is the wall time of the text operations rebuilt for it.
	ModifiedAt string
}

// Recover takes in a device's states after a restore from backup
// (notes-spec §5.8): it stores, as operations, whatever the states hold
// that the user's data lacks. Rebuilt operations keep their actor and
// clock where the states record them, so recovering again, or from
// another device, stores nothing twice. It refuses with
// ErrGenerationMismatch when the user's generation is not `generation`,
// and returns the user's generation.
func (s *Store) Recover(ctx context.Context, subject, generation string, reg *registry.State, notes []RecoveredNote) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()
	userID, current, err := s.user(ctx, tx, subject)
	if err != nil {
		return "", err
	}
	if current != generation {
		return current, ErrGenerationMismatch
	}
	now := s.now()
	nowText := now.UTC().Format(time.RFC3339)
	var ops []Op
	if reg != nil {
		r, err := loadRegistry(ctx, tx, userID)
		if err != nil {
			return "", err
		}
		missing, err := r.MissingOperations(*reg)
		if err != nil {
			return "", fmt.Errorf("%w: registry: %v", ErrInvalidState, err)
		}
		for _, op := range missing {
			wallTime := nowText
			if op.Type == registry.OpCreateNote {
				wallTime = op.Metadata.CreatedAt
			}
			payload, err := json.Marshal(op)
			if err != nil {
				return "", err
			}
			ops = append(ops, Op{Scope: ScopeRegistry, ResourceID: ScopeRegistry, Actor: op.ActorID, Clock: op.Lamport, WallTime: wallTime, Payload: payload})
		}
	}
	// Deletes are rebuilt under an actor of this recovery's own.
	deleter := "recovery-" + newGeneration()
	for _, n := range notes {
		doc, _, err := loadNote(ctx, tx, userID, n.NoteID)
		if err != nil {
			return "", err
		}
		missing, err := doc.MissingOperations(n.State, deleter)
		if err != nil {
			return "", fmt.Errorf("%w: note %s: %v", ErrInvalidState, n.NoteID, err)
		}
		wallTime := nowText
		if t, err := time.Parse(time.RFC3339, n.ModifiedAt); err == nil {
			wallTime = t.Format(time.RFC3339)
		}
		for _, op := range missing {
			payload, err := json.Marshal(op)
			if err != nil {
				return "", err
			}
			ops = append(ops, Op{Scope: ScopeNote, ResourceID: n.NoteID, Actor: op.ActorID, Clock: op.Lamport, WallTime: wallTime, Payload: payload})
		}
	}
	// A note this device edited after it was purged is not stored; it
	// comes back with the device's next push, which asks for a restore.
	if _, err := storeOps(ctx, tx, userID, ops, now); err != nil {
		return "", err
	}
	return current, tx.Commit()
}

// RestoreTo makes a user's data what a backup taken at server sequence
// `keep` would restore: later operations and attachments are gone, the
// states are rebuilt from the rest, and the user gets a new generation. It
// is for tests, which simulate a restore for their own user (notes-spec
// §5.1).
func (s *Store) RestoreTo(ctx context.Context, subject string, keep int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	userID, _, err := s.user(ctx, tx, subject)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM ops WHERE user_id = ? AND server_seq > ?`, userID, keep); err != nil {
		return fmt.Errorf("restore: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM attachments WHERE user_id = ? AND after_seq > ?`, userID, keep); err != nil {
		return fmt.Errorf("restore: %w", err)
	}
	for _, table := range []string{"registry_states", "note_states", "clients", "tombstones"} {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE user_id = ?`, userID); err != nil {
			return fmt.Errorf("restore: %w", err)
		}
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT server_seq, scope, resource_id, actor, clock, wall_time, payload, received_at
		FROM ops WHERE user_id = ? ORDER BY server_seq`, userID)
	if err != nil {
		return err
	}
	type kept struct {
		op         Op
		receivedAt time.Time
	}
	var log []kept
	for rows.Next() {
		var k kept
		var payload, receivedAt string
		if err := rows.Scan(&k.op.ServerSeq, &k.op.Scope, &k.op.ResourceID, &k.op.Actor, &k.op.Clock, &k.op.WallTime, &payload, &receivedAt); err != nil {
			_ = rows.Close()
			return err
		}
		k.op.Payload = []byte(payload)
		if k.receivedAt, err = time.Parse(timeLayout, receivedAt); err != nil {
			_ = rows.Close()
			return err
		}
		log = append(log, k)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	// The kept log is applied again as it was received, purges and
	// restores included.
	for _, k := range log {
		b := newBatch(ctx, tx, userID, k.receivedAt)
		if err := b.replay(k.op); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE users SET generation = ? WHERE id = ?`, newGeneration(), userID); err != nil {
		return err
	}
	return tx.Commit()
}
