package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/aggregat4/a4s/apps/notes/server/internal/registry"
	"github.com/aggregat4/a4s/apps/notes/server/internal/rga"
)

// ShareToken lets the iOS Shortcut create notes for a user (notes-spec §8,
// §12). The token itself is shown once, when it is made; only its hash is
// kept.
type ShareToken struct {
	ID string
	// Label names the device the Shortcut runs on; its notes record it.
	Label string
	// TimeZone is the IANA zone its notes are created in.
	TimeZone   string
	CreatedAt  time.Time
	LastUsedAt time.Time // zero when it was never used
}

// ErrNoShareToken is returned for a token that does not exist, or no longer.
var ErrNoShareToken = errors.New("store: no such share token")

// tokenPrefix marks a Notes share token, so one is recognized when found.
const tokenPrefix = "a4n_"

func randomString(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// CreateShareToken makes a share token for a user and returns it with the
// token itself, which is not kept.
func (s *Store) CreateShareToken(ctx context.Context, subject, label, timeZone string) (ShareToken, string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ShareToken{}, "", err
	}
	defer func() { _ = tx.Rollback() }()
	userID, _, err := s.user(ctx, tx, subject)
	if err != nil {
		return ShareToken{}, "", err
	}
	t := ShareToken{ID: randomString(12), Label: label, TimeZone: timeZone, CreatedAt: s.now().UTC()}
	token := tokenPrefix + randomString(32)
	if _, err := tx.ExecContext(ctx, `INSERT INTO share_tokens (id, user_id, hash, label, time_zone, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		t.ID, userID, tokenHash(token), label, timeZone, timestamp(t.CreatedAt)); err != nil {
		return ShareToken{}, "", fmt.Errorf("create share token: %w", err)
	}
	return t, token, tx.Commit()
}

// ShareTokens returns a user's share tokens, oldest first.
func (s *Store) ShareTokens(ctx context.Context, subject string) ([]ShareToken, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT t.id, t.label, t.time_zone, t.created_at, t.last_used_at
		FROM share_tokens t JOIN users u ON u.id = t.user_id
		WHERE u.subject = ? ORDER BY t.created_at, t.id`, subject)
	if err != nil {
		return nil, fmt.Errorf("load share tokens: %w", err)
	}
	defer func() { _ = rows.Close() }()
	tokens := []ShareToken{}
	for rows.Next() {
		t, err := scanShareToken(rows.Scan)
		if err != nil {
			return nil, err
		}
		tokens = append(tokens, t)
	}
	return tokens, rows.Err()
}

func scanShareToken(scan func(dest ...any) error, more ...any) (ShareToken, error) {
	var t ShareToken
	var createdAt, lastUsedAt string
	if err := scan(append([]any{&t.ID, &t.Label, &t.TimeZone, &createdAt, &lastUsedAt}, more...)...); err != nil {
		return ShareToken{}, err
	}
	var err error
	if t.CreatedAt, err = time.Parse(timeLayout, createdAt); err != nil {
		return ShareToken{}, err
	}
	if lastUsedAt != "" {
		if t.LastUsedAt, err = time.Parse(timeLayout, lastUsedAt); err != nil {
			return ShareToken{}, err
		}
	}
	return t, nil
}

// RevokeShareToken deletes one of a user's share tokens, or returns
// ErrNoShareToken.
func (s *Store) RevokeShareToken(ctx context.Context, subject, id string) error {
	result, err := s.db.ExecContext(ctx, `
		DELETE FROM share_tokens WHERE id = ? AND user_id = (SELECT id FROM users WHERE subject = ?)`, id, subject)
	if err != nil {
		return fmt.Errorf("revoke share token: %w", err)
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrNoShareToken
	}
	return nil
}

// UseShareToken returns the user a token belongs to and the token, and
// records that it was used, or returns ErrNoShareToken.
func (s *Store) UseShareToken(ctx context.Context, token string) (string, ShareToken, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", ShareToken{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var subject string
	row := tx.QueryRowContext(ctx, `
		SELECT t.id, t.label, t.time_zone, t.created_at, t.last_used_at, u.subject
		FROM share_tokens t JOIN users u ON u.id = t.user_id WHERE t.hash = ?`, tokenHash(token))
	t, err := scanShareToken(row.Scan, &subject)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ShareToken{}, ErrNoShareToken
	}
	if err != nil {
		return "", ShareToken{}, fmt.Errorf("load share token: %w", err)
	}
	t.LastUsedAt = s.now().UTC()
	if _, err := tx.ExecContext(ctx, `UPDATE share_tokens SET last_used_at = ? WHERE id = ?`, timestamp(t.LastUsedAt), t.ID); err != nil {
		return "", ShareToken{}, fmt.Errorf("use share token: %w", err)
	}
	return subject, t, tx.Commit()
}

// NewNote is a note the server makes itself, from a share (notes-spec §5.2).
type NewNote struct {
	NoteID   string
	Metadata registry.Metadata
	Text     string
	// WallTime is when the note was made, RFC 3339: its operations' wall time.
	WallTime string
	// Attachments are the files the text refers to.
	Attachments []Attachment
}

// CreateNote stores a note's attachments, then its createNote and text
// operations, under a fresh actor id, in one transaction. Devices receive
// them through the normal pull.
func (s *Store) CreateNote(ctx context.Context, subject string, n NewNote) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	userID, _, err := s.user(ctx, tx, subject)
	if err != nil {
		return err
	}
	now := s.now()
	// Attachments first, so they come before the operations that refer to
	// them, as a device's push does (notes-spec §11).
	for _, a := range n.Attachments {
		if Hash(a.Data) != a.Hash {
			return ErrHashMismatch
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO attachments (user_id, hash, media_type, size, data, after_seq, created_at)
			VALUES (?, ?, ?, ?, ?, (SELECT COALESCE(MAX(server_seq), 0) FROM ops WHERE user_id = ?), ?)
			ON CONFLICT (user_id, hash) DO NOTHING`,
			userID, a.Hash, a.MediaType, len(a.Data), a.Data, userID, timestamp(now)); err != nil {
			return fmt.Errorf("store attachment: %w", err)
		}
	}
	r, err := loadRegistry(ctx, tx, userID)
	if err != nil {
		return err
	}
	// A fresh actor per note (notes-spec §4.6): the server never edits a
	// note again, so it never needs to continue an actor's numbering.
	actor := randomString(9)
	create := registry.Operation{Type: registry.OpCreateNote, ActorID: actor, Lamport: r.Lamport() + 1, NoteID: n.NoteID, Metadata: &n.Metadata}
	payload, err := json.Marshal(create)
	if err != nil {
		return err
	}
	ops := []Op{{Scope: ScopeRegistry, ResourceID: ScopeRegistry, Actor: actor, Clock: create.Lamport, WallTime: n.WallTime, Payload: payload}}
	if n.Text != "" {
		insert := rga.NewDocument(actor).Insert(rga.RootID(), n.Text)
		if payload, err = json.Marshal(insert); err != nil {
			return err
		}
		ops = append(ops, Op{Scope: ScopeNote, ResourceID: n.NoteID, Actor: actor, Clock: insert.Lamport, WallTime: n.WallTime, Payload: payload})
	}
	if _, err := storeOps(ctx, tx, userID, ops, now); err != nil {
		return err
	}
	return tx.Commit()
}
