package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// Attachment is a file a note embeds (notes-spec §11). It is named by the
// SHA-256 of its bytes and never changes.
type Attachment struct {
	Hash      string
	MediaType string
	Data      []byte
}

var (
	// ErrHashMismatch is returned for an attachment whose bytes do not have
	// the hash it was stored under.
	ErrHashMismatch = errors.New("store: the attachment's bytes do not have its hash")
	// ErrNotFound is returned for an attachment the user does not have.
	ErrNotFound = errors.New("store: no such attachment")
)

// Hash returns the hash an attachment with these bytes is stored under.
func Hash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// PutAttachment stores an attachment for a user. Storing one the user has
// already changes nothing.
func (s *Store) PutAttachment(ctx context.Context, subject string, a Attachment) error {
	if Hash(a.Data) != a.Hash {
		return ErrHashMismatch
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	userID, _, err := s.user(ctx, tx, subject)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO attachments (user_id, hash, media_type, size, data, after_seq, created_at)
		VALUES (?, ?, ?, ?, ?, (SELECT COALESCE(MAX(server_seq), 0) FROM ops WHERE user_id = ?), ?)
		ON CONFLICT (user_id, hash) DO NOTHING`,
		userID, a.Hash, a.MediaType, len(a.Data), a.Data, userID, timestamp(s.now())); err != nil {
		return fmt.Errorf("store attachment: %w", err)
	}
	return tx.Commit()
}

// Attachment returns one of a user's attachments, or ErrNotFound.
func (s *Store) Attachment(ctx context.Context, subject, hash string) (Attachment, error) {
	a := Attachment{Hash: hash}
	err := s.db.QueryRowContext(ctx, `
		SELECT a.media_type, a.data FROM attachments a JOIN users u ON u.id = a.user_id
		WHERE u.subject = ? AND a.hash = ?`, subject, hash).Scan(&a.MediaType, &a.Data)
	if errors.Is(err, sql.ErrNoRows) {
		return Attachment{}, ErrNotFound
	}
	if err != nil {
		return Attachment{}, fmt.Errorf("load attachment: %w", err)
	}
	return a, nil
}

// MissingAttachments returns those of the hashes the user has no
// attachment for, in the order given, each once.
func (s *Store) MissingAttachments(ctx context.Context, subject string, hashes []string) ([]string, error) {
	missing := []string{}
	if len(hashes) == 0 {
		return missing, nil
	}
	args := []any{subject}
	for _, h := range hashes {
		args = append(args, h)
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT a.hash FROM attachments a JOIN users u ON u.id = a.user_id
		WHERE u.subject = ? AND a.hash IN (`+strings.TrimSuffix(strings.Repeat("?,", len(hashes)), ",")+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("find attachments: %w", err)
	}
	defer func() { _ = rows.Close() }()
	have := map[string]bool{}
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			return nil, err
		}
		have[h] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, h := range hashes {
		if !have[h] {
			missing = append(missing, h)
			have[h] = true
		}
	}
	return missing, nil
}
