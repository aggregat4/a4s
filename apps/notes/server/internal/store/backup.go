package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"

	"github.com/aggregat4/a4s/apps/notes/server/internal/export"
	_ "modernc.org/sqlite"
)

// Backup writes a consistent copy of the database to path, which must not
// exist yet, while the server keeps serving (notes-spec §13). The copy is
// checked before Backup returns.
func (s *Store) Backup(ctx context.Context, path string) error {
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("backup: %s already exists", path)
	}
	// VACUUM INTO copies the database as one read transaction sees it.
	if _, err := s.db.ExecContext(ctx, `VACUUM INTO ?`, path); err != nil {
		_ = os.Remove(path)
		return fmt.Errorf("backup: %w", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return err
	}
	b, err := OpenBackup(path)
	if err != nil {
		return err
	}
	defer func() { _ = b.Close() }()
	var result string
	if err := b.db.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&result); err != nil {
		return fmt.Errorf("check backup: %w", err)
	}
	if result != "ok" {
		return fmt.Errorf("check backup: %s", result)
	}
	return nil
}

// OpenBackup opens a backup Backup wrote, only for reading. It does not
// change the file.
func OpenBackup(path string) (*Store, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&_pragma=query_only(1)")
	if err != nil {
		return nil, fmt.Errorf("open backup: %w", err)
	}
	db.SetMaxOpenConns(1)
	return &Store{db: db}, nil
}

// Subjects returns the OIDC subject of every user, sorted.
func (s *Store) Subjects(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT subject FROM users ORDER BY subject`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var subjects []string
	for rows.Next() {
		var subject string
		if err := rows.Scan(&subject); err != nil {
			return nil, err
		}
		subjects = append(subjects, subject)
	}
	return subjects, rows.Err()
}

// ExportNotes returns every note of a user with its registry entry and text,
// for the Markdown export (notes-spec §10).
func (s *Store) ExportNotes(ctx context.Context, subject string) ([]export.Note, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var userID int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM users WHERE subject = ?`, subject).Scan(&userID); err != nil {
		return nil, fmt.Errorf("user %s: %w", subject, err)
	}
	reg, err := loadRegistry(ctx, tx, userID)
	if err != nil {
		return nil, err
	}
	var notes []export.Note
	for _, id := range reg.NoteIDs() {
		entry, _ := reg.Note(id)
		doc, _, err := loadNote(ctx, tx, userID, id)
		if err != nil {
			return nil, err
		}
		notes = append(notes, export.Note{ID: id, Note: entry, Text: doc.VisibleText()})
	}
	return notes, nil
}

// NewGenerations gives every user a new server generation, after the
// database was restored from a backup (notes-spec §5.1, §13), so every
// device recovers what the backup lacks (§5.8), and revokes every share
// token, as the backup may hold ones revoked since. It returns how many users
// there are.
func (s *Store) NewGenerations(ctx context.Context) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.QueryContext(ctx, `SELECT id FROM users`)
	if err != nil {
		return 0, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET generation = ? WHERE id = ?`, newGeneration(), id); err != nil {
			return 0, err
		}
	}
	// The sessions' cursors were for the old generations.
	if _, err := tx.ExecContext(ctx, `DELETE FROM clients`); err != nil {
		return 0, err
	}
	// The backup may hold share tokens revoked since it was taken.
	if _, err := tx.ExecContext(ctx, `DELETE FROM share_tokens`); err != nil {
		return 0, err
	}
	return len(ids), tx.Commit()
}
