package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// snapshotColumns are a snapshot's columns, as Snapshot holds them, from
// a table called sn.
const snapshotColumns = `sn.url, sn.final_url, sn.fetched, sn.content_type, sn.title, sn.text, sn.sha256`

// keepRead keeps a page read now, and records it as its link's page as
// last read; a page kept from before is kept already. A page whose text,
// title and address are those of the link's page as last read is that
// page, and not kept again. It returns the page's snapshot id. The link is
// the entry's link at the page's URL.
func keepRead(ctx context.Context, tx *sql.Tx, entryID int64, read PageRead) (int64, error) {
	if read.SnapshotID != 0 {
		return read.SnapshotID, nil
	}
	var same int64
	err := tx.QueryRowContext(ctx, `
		SELECT sn.id FROM resources r JOIN snapshots sn ON sn.id = r.read_snapshot_id
		WHERE r.entry_id = ? AND r.url = ? AND sn.text = ? AND sn.title = ? AND sn.final_url = ?`,
		entryID, read.Snapshot.URL, read.Snapshot.Text, read.Snapshot.Title, read.Snapshot.FinalURL).Scan(&same)
	switch {
	case err == nil:
		return same, nil
	case !errors.Is(err, sql.ErrNoRows):
		return 0, err
	}
	id, err := insertSnapshot(ctx, tx, read.Snapshot)
	if err != nil {
		return 0, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE resources SET read_snapshot_id = ? WHERE entry_id = ? AND url = ?`,
		id, entryID, read.Snapshot.URL)
	return id, err
}

// RecordPageRead keeps a page as its link's page as last read, unless a
// curator changed the link's address meanwhile. A page whose text is the
// one last read is not kept again.
func (s *Store) RecordPageRead(ctx context.Context, resourceID int64, url string, page Snapshot) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var same bool
	err = tx.QueryRowContext(ctx, `
		SELECT COALESCE((SELECT sn.text = ? FROM snapshots sn WHERE sn.id = r.read_snapshot_id), 0)
		FROM resources r WHERE r.id = ? AND r.url = ?`, page.Text, resourceID, url).Scan(&same)
	if errors.Is(err, sql.ErrNoRows) || same {
		return nil
	}
	if err != nil {
		return err
	}
	id, err := insertSnapshot(ctx, tx, page)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE resources SET read_snapshot_id = ? WHERE id = ?`, id, resourceID); err != nil {
		return err
	}
	return tx.Commit()
}

// ChangedLink is a link whose page, as last read, differs from the page
// its annotation or its entry's post was drafted from.
type ChangedLink struct {
	ResourceID int64
	EntryID    int64
	EntryTitle string
	URL        string
	Title      string
	// Annotation and Post say what was drafted from the page as it was.
	Annotation bool
	Post       bool
	Read       time.Time // when the page was last read
}

// ChangedLinks returns the links of the catalog's entries whose pages
// changed since what the portal wrote about them was drafted, by entry;
// with entryID, only that entry's.
func (s *Store) ChangedLinks(ctx context.Context, entryID int64) ([]ChangedLink, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT r.id, r.entry_id, e.title, r.url, r.title,
		       COALESCE(a.text != n.text, 0), COALESCE(p.text != n.text, 0), n.fetched
		FROM resources r
		JOIN entries e ON e.id = r.entry_id AND e.discarded IS NULL
		JOIN snapshots n ON n.id = r.read_snapshot_id
		LEFT JOIN snapshots a ON a.id = r.annotation_snapshot_id
		LEFT JOIN snapshots p ON p.id = r.post_snapshot_id
		WHERE (a.text != n.text OR p.text != n.text) AND (?1 = 0 OR r.entry_id = ?1)
		ORDER BY e.title COLLATE NOCASE, e.id, r.position, r.id`, entryID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var links []ChangedLink
	for rows.Next() {
		var l ChangedLink
		var read int64
		if err := rows.Scan(&l.ResourceID, &l.EntryID, &l.EntryTitle, &l.URL, &l.Title, &l.Annotation, &l.Post,
			&read); err != nil {
			return nil, err
		}
		l.Read = time.Unix(read, 0).UTC()
		links = append(links, l)
	}
	return links, rows.Err()
}

// KeepAnnotation records that a link's annotation still holds for its page
// as last read.
func (s *Store) KeepAnnotation(ctx context.Context, resourceID int64) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE resources SET annotation_snapshot_id = read_snapshot_id
		WHERE id = ? AND read_snapshot_id IS NOT NULL`, resourceID)
	if err != nil {
		return err
	}
	return requireOneRow(res)
}

// KeepPost records that an entry's post still holds for its links' pages
// as last read.
func (s *Store) KeepPost(ctx context.Context, entryID int64) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE resources SET post_snapshot_id = read_snapshot_id
		WHERE entry_id = ? AND post_snapshot_id IS NOT NULL AND read_snapshot_id IS NOT NULL`, entryID)
	return err
}
