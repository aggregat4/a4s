package store

import (
	"context"
	"database/sql"
	"errors"
)

// Counts are the catalog's sizes, for the health page.
type Counts struct {
	Entries  int
	Verified int
	Links    int
	Images   int // published images
	// Waiting counts the proposed links, entries, images and locations a
	// curator has yet to review.
	Waiting int
}

// CatalogCounts counts the catalog and what waits for review.
func (s *Store) CatalogCounts(ctx context.Context) (Counts, error) {
	var c Counts
	err := s.db.QueryRowContext(ctx, `
		SELECT (SELECT COUNT(*) FROM entries WHERE discarded IS NULL),
		       (SELECT COUNT(*) FROM entries WHERE discarded IS NULL AND verified IS NOT NULL),
		       (SELECT COUNT(*) FROM resources r JOIN entries e ON e.id = r.entry_id WHERE e.discarded IS NULL),
		       (SELECT COUNT(*) FROM images i JOIN entries e ON e.id = i.entry_id
		        WHERE i.state = 'approved' AND i.published AND e.discarded IS NULL),
		       (SELECT COUNT(*) FROM proposals WHERE state = 'pending')
		     + (SELECT COUNT(*) FROM entry_proposals WHERE state = 'pending')
		     + (SELECT COUNT(*) FROM images WHERE state = 'proposed')
		     + (SELECT COUNT(*)`+pendingLocations+`)`).
		Scan(&c.Entries, &c.Verified, &c.Links, &c.Images, &c.Waiting)
	return c, err
}

// EntriesWithoutLinks returns the entries that have no link yet, in the
// index's order.
func (s *Store) EntriesWithoutLinks(ctx context.Context) ([]Entry, error) {
	return s.queryEntries(ctx, `SELECT `+entryColumns+` FROM entries
		WHERE discarded IS NULL AND NOT EXISTS (SELECT 1 FROM resources r WHERE r.entry_id = entries.id)
		ORDER BY year IS NULL, year, title COLLATE NOCASE, id`)
}

// UnverifiedEntries returns the catalog's entries no curator has confirmed
// yet, oldest first.
func (s *Store) UnverifiedEntries(ctx context.Context) ([]Entry, error) {
	return s.queryEntries(ctx, `SELECT `+entryColumns+` FROM entries
		WHERE discarded IS NULL AND verified IS NULL ORDER BY created, id`)
}

// VerifyEntry records that a curator confirmed the entry, or takes that
// back.
func (s *Store) VerifyEntry(ctx context.Context, id int64, verified bool) error {
	var at any
	if verified {
		at = s.timestamp()
	}
	res, err := s.db.ExecContext(ctx, `UPDATE entries SET verified = ? WHERE id = ? AND discarded IS NULL`, at, id)
	if err != nil {
		return err
	}
	return requireOneRow(res)
}

// DiscardEntry hides an entry, with its links and images, and keeps it so
// that nothing proposes it again. Pending link proposals for it wait on,
// for no entry. It fails with ErrNotPending when the entry is discarded
// already.
func (s *Store) DiscardEntry(ctx context.Context, id int64, reason string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := entryDiscarded(ctx, tx, id, false); err != nil {
		return err
	}
	now := s.timestamp()
	if _, err := tx.ExecContext(ctx, `UPDATE entries SET discarded = ?, discard_reason = ?, updated = ? WHERE id = ?`,
		now, reason, now, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE proposals SET entry_id = NULL WHERE entry_id = ? AND state = 'pending'`,
		id); err != nil {
		return err
	}
	return tx.Commit()
}

// ErrMerged is returned for an entry that was merged into another: what it
// had belongs to that entry now.
var ErrMerged = errors.New("the entry was merged into another")

// RestoreEntry puts a discarded entry back in the catalog as it was. It
// fails with ErrNotPending when the entry is not discarded, and with
// ErrMerged when it was merged.
func (s *Store) RestoreEntry(ctx context.Context, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := entryDiscarded(ctx, tx, id, true); err != nil {
		return err
	}
	var merged bool
	if err := tx.QueryRowContext(ctx, `SELECT merged_into IS NOT NULL FROM entries WHERE id = ?`, id).Scan(&merged); err != nil {
		return err
	}
	if merged {
		return ErrMerged
	}
	if _, err := tx.ExecContext(ctx, `UPDATE entries SET discarded = NULL, discard_reason = '', updated = ? WHERE id = ?`,
		s.timestamp(), id); err != nil {
		return err
	}
	return tx.Commit()
}

// entryDiscarded checks that an entry exists and is discarded, or not.
func entryDiscarded(ctx context.Context, tx *sql.Tx, id int64, want bool) error {
	var discarded bool
	err := tx.QueryRowContext(ctx, `SELECT discarded IS NOT NULL FROM entries WHERE id = ?`, id).Scan(&discarded)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if discarded != want {
		return ErrNotPending
	}
	return nil
}
