package store

import "context"

// Counts are the catalog's sizes, for the health page.
type Counts struct {
	Entries int
	Links   int
	Images  int // published images
	// Waiting counts the proposed links, entries and images a curator has
	// yet to review.
	Waiting int
}

// CatalogCounts counts the catalog and what waits for review.
func (s *Store) CatalogCounts(ctx context.Context) (Counts, error) {
	var c Counts
	err := s.db.QueryRowContext(ctx, `
		SELECT (SELECT COUNT(*) FROM entries),
		       (SELECT COUNT(*) FROM resources),
		       (SELECT COUNT(*) FROM images WHERE state = 'approved' AND published),
		       (SELECT COUNT(*) FROM proposals WHERE state = 'pending')
		     + (SELECT COUNT(*) FROM entry_proposals WHERE state = 'pending')
		     + (SELECT COUNT(*) FROM images WHERE state = 'proposed')`).
		Scan(&c.Entries, &c.Links, &c.Images, &c.Waiting)
	return c, err
}

// EntriesWithoutLinks returns the entries that have no link yet, in the
// index's order.
func (s *Store) EntriesWithoutLinks(ctx context.Context) ([]Entry, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+entryColumns+` FROM entries
		WHERE NOT EXISTS (SELECT 1 FROM resources r WHERE r.entry_id = entries.id)
		ORDER BY year IS NULL, year, title COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var entries []Entry
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}
