package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aggregat4/a4s/apps/notes/server/internal/export"
	"github.com/aggregat4/a4s/apps/notes/server/internal/registry"
	"github.com/aggregat4/a4s/apps/notes/server/internal/rga"
)

// ErrInvalidOp says that a pushed operation cannot be stored as it is.
var ErrInvalidOp = errors.New("store: invalid operation")

// RestoreRequired names a purged note a push had operations for. The
// server stored nothing for it; the device that has the note restores it
// into Trash, answering this purge (notes-spec §4.5).
type RestoreRequired struct {
	NoteID            string
	PurgedAtServerSeq int64
}

// batch stores the operations of one push, or of one recovery, in order.
// Ordinary operations are applied together; a purge or a restore first
// applies those before it, as it depends on the order the server gives it.
type batch struct {
	ctx    context.Context
	tx     *sql.Tx
	userID int64
	now    time.Time

	registryOps []Op
	noteOps     map[string][]Op
	noteOrder   []string

	// The tombstones looked up so far: a note's purge sequence, 0 for none.
	tombstones map[string]int64
	// Hashes of attachments purged notes referred to, which may now be unused.
	unused          map[string]bool
	restoreRequired []RestoreRequired
}

func newBatch(ctx context.Context, tx *sql.Tx, userID int64, now time.Time) *batch {
	return &batch{ctx: ctx, tx: tx, userID: userID, now: now, noteOps: map[string][]Op{}, tombstones: map[string]int64{}, unused: map[string]bool{}, restoreRequired: []RestoreRequired{}}
}

// tombstone returns the server sequence of the purge that removed a note,
// or 0 when the note is not purged.
func (b *batch) tombstone(noteID string) (int64, error) {
	if seq, ok := b.tombstones[noteID]; ok {
		return seq, nil
	}
	var seq int64
	err := b.tx.QueryRowContext(b.ctx, `SELECT purged_at_seq FROM tombstones WHERE user_id = ? AND note_id = ?`, b.userID, noteID).Scan(&seq)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("load tombstone: %w", err)
	}
	b.tombstones[noteID] = seq
	return seq, nil
}

// add stores an operation, unless it is stored already or is for a purged
// note.
func (b *batch) add(op Op) error {
	noteID := op.ResourceID
	var payload registry.Operation
	if op.Scope == ScopeRegistry {
		if err := json.Unmarshal(op.Payload, &payload); err != nil {
			return fmt.Errorf("registry op: %w", err)
		}
		noteID = payload.NoteID
	}
	purgedAt, err := b.tombstone(noteID)
	if err != nil {
		return err
	}
	isPurge := op.Scope == ScopeRegistry && payload.Type == registry.OpPurgeNote
	isRestore := op.Scope == ScopeRegistry && payload.Type == registry.OpRestoreNote
	switch {
	case purgedAt != 0 && isRestore && payload.PurgedAtServerSeq == purgedAt:
		return b.store(op, func(seq int64) error { return b.restore(noteID, op, payload) })
	case purgedAt != 0:
		// Nothing is stored for a purged note. Its edits need a restore; a
		// purge again changes nothing, and a restore answering an earlier
		// purge is refused: the edits with it ask for a restore again.
		if !isPurge && !isRestore && !b.asked(noteID) {
			b.restoreRequired = append(b.restoreRequired, RestoreRequired{NoteID: noteID, PurgedAtServerSeq: purgedAt})
		}
		return nil
	case isRestore:
		// Another device restored the note first, or this restore was stored
		// before: the edits that come with it are stored as they are.
		return nil
	case isPurge:
		return b.store(op, func(seq int64) error { return b.purge(noteID, seq, payload) })
	}
	return b.store(op, func(int64) error {
		if op.Scope == ScopeRegistry {
			b.registryOps = append(b.registryOps, op)
			return nil
		}
		if _, ok := b.noteOps[op.ResourceID]; !ok {
			b.noteOrder = append(b.noteOrder, op.ResourceID)
		}
		b.noteOps[op.ResourceID] = append(b.noteOps[op.ResourceID], op)
		return nil
	})
}

// replay applies an operation that is in the log already, as add applied
// it when it was stored.
func (b *batch) replay(op Op) error {
	if op.Scope == ScopeNote {
		return applyToNote(b.ctx, b.tx, b.userID, op.ResourceID, []Op{op}, b.now)
	}
	var payload registry.Operation
	if err := json.Unmarshal(op.Payload, &payload); err != nil {
		return fmt.Errorf("registry op: %w", err)
	}
	switch payload.Type {
	case registry.OpPurgeNote:
		return b.purge(payload.NoteID, op.ServerSeq, payload)
	case registry.OpRestoreNote:
		return b.restore(payload.NoteID, op, payload)
	}
	return applyToRegistry(b.ctx, b.tx, b.userID, []Op{op})
}

func (b *batch) asked(noteID string) bool {
	for _, r := range b.restoreRequired {
		if r.NoteID == noteID {
			return true
		}
	}
	return false
}

// store adds an operation to the log and, if it was not there yet, calls
// stored with its server sequence.
func (b *batch) store(op Op, stored func(seq int64) error) error {
	var seq int64
	err := b.tx.QueryRowContext(b.ctx, `
		INSERT INTO ops (user_id, scope, resource_id, actor, clock, wall_time, payload, received_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (user_id, actor, clock, scope, resource_id) DO NOTHING
		RETURNING server_seq`,
		b.userID, op.Scope, op.ResourceID, op.Actor, op.Clock, op.WallTime, string(op.Payload), timestamp(b.now)).Scan(&seq)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil // stored before
	case err != nil:
		return fmt.Errorf("store op: %w", err)
	}
	return stored(seq)
}

// flush applies the ordinary operations stored so far to the states.
func (b *batch) flush() error {
	if len(b.registryOps) > 0 {
		if err := applyToRegistry(b.ctx, b.tx, b.userID, b.registryOps); err != nil {
			return err
		}
	}
	for _, noteID := range b.noteOrder {
		if err := applyToNote(b.ctx, b.tx, b.userID, noteID, b.noteOps[noteID], b.now); err != nil {
			return err
		}
	}
	b.registryOps, b.noteOps, b.noteOrder = nil, map[string][]Op{}, nil
	return nil
}

// purge applies a purge stored at server sequence seq: the note's earlier
// operations and its state are removed, and a tombstone keeps the purge
// (notes-spec §4.5). Purging is the only thing that removes operations
// from the log.
func (b *batch) purge(noteID string, seq int64, op registry.Operation) error {
	if err := b.flush(); err != nil {
		return err
	}
	r, err := loadRegistry(b.ctx, b.tx, b.userID)
	if err != nil {
		return err
	}
	r.Apply(op)
	if err := saveRegistry(b.ctx, b.tx, b.userID, r); err != nil {
		return err
	}
	if !r.Purged(noteID) {
		return nil // a purge from before the note was restored
	}
	doc, _, err := loadNote(b.ctx, b.tx, b.userID, noteID)
	if err != nil {
		return err
	}
	for _, hash := range export.AttachmentHashes(doc.VisibleText()) {
		b.unused[hash] = true
	}
	if _, err := b.tx.ExecContext(b.ctx, `
		DELETE FROM ops WHERE user_id = ? AND server_seq < ?
		AND ((scope = ? AND resource_id = ?) OR (scope = ? AND json_extract(payload, '$.noteId') = ?))`,
		b.userID, seq, ScopeNote, noteID, ScopeRegistry, noteID); err != nil {
		return fmt.Errorf("purge ops: %w", err)
	}
	if _, err := b.tx.ExecContext(b.ctx, `DELETE FROM note_states WHERE user_id = ? AND note_id = ?`, b.userID, noteID); err != nil {
		return fmt.Errorf("purge note: %w", err)
	}
	if _, err := b.tx.ExecContext(b.ctx, `
		INSERT INTO tombstones (user_id, note_id, purged_at_seq) VALUES (?, ?, ?)
		ON CONFLICT (user_id, note_id) DO UPDATE SET purged_at_seq = excluded.purged_at_seq`, b.userID, noteID, seq); err != nil {
		return fmt.Errorf("save tombstone: %w", err)
	}
	b.tombstones[noteID] = seq
	return nil
}

// restore applies a stored restore: the note is back, in Trash, with the
// text the restore carries, and its tombstone is gone.
func (b *batch) restore(noteID string, op Op, payload registry.Operation) error {
	if err := b.flush(); err != nil {
		return err
	}
	r, err := loadRegistry(b.ctx, b.tx, b.userID)
	if err != nil {
		return err
	}
	r.Apply(payload)
	if r.Purged(noteID) {
		return fmt.Errorf("%w: the restore of %s is not later than the purge it answers", ErrInvalidOp, noteID)
	}
	if err := saveRegistry(b.ctx, b.tx, b.userID, r); err != nil {
		return err
	}
	doc, _, err := loadNote(b.ctx, b.tx, b.userID, noteID)
	if err != nil {
		return err
	}
	if err := doc.MergeState(*payload.State); err != nil {
		return fmt.Errorf("restore note %s: %w", noteID, err)
	}
	if err := saveNote(b.ctx, b.tx, b.userID, noteID, doc, madeAt(op.WallTime, b.now)); err != nil {
		return err
	}
	if _, err := b.tx.ExecContext(b.ctx, `DELETE FROM tombstones WHERE user_id = ? AND note_id = ?`, b.userID, noteID); err != nil {
		return fmt.Errorf("remove tombstone: %w", err)
	}
	b.tombstones[noteID] = 0
	return nil
}

// collectAttachments removes the attachments purged notes referred to that
// no note, in Trash or not, refers to any more (notes-spec §11).
func (b *batch) collectAttachments() error {
	if len(b.unused) == 0 {
		return nil
	}
	rows, err := b.tx.QueryContext(b.ctx, `SELECT note_id, state FROM note_states WHERE user_id = ?`, b.userID)
	if err != nil {
		return fmt.Errorf("load notes: %w", err)
	}
	var states []string
	for rows.Next() {
		var noteID, state string
		if err := rows.Scan(&noteID, &state); err != nil {
			_ = rows.Close()
			return err
		}
		states = append(states, state)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, stored := range states {
		var state rga.State
		if err := json.Unmarshal([]byte(stored), &state); err != nil {
			return fmt.Errorf("read note: %w", err)
		}
		doc, err := rga.LoadState(serverActor, state)
		if err != nil {
			return fmt.Errorf("read note: %w", err)
		}
		for _, hash := range export.AttachmentHashes(doc.VisibleText()) {
			delete(b.unused, hash)
		}
	}
	if len(b.unused) == 0 {
		return nil
	}
	args := []any{b.userID}
	for hash := range b.unused {
		args = append(args, hash)
	}
	if _, err := b.tx.ExecContext(b.ctx, `DELETE FROM attachments WHERE user_id = ? AND hash IN (`+strings.TrimSuffix(strings.Repeat("?,", len(b.unused)), ",")+`)`, args...); err != nil {
		return fmt.Errorf("remove attachments: %w", err)
	}
	return nil
}
