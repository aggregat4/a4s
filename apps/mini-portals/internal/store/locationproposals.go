package store

import (
	"context"
	"database/sql"
)

// LocationProposal is a location suggested for an entry, waiting for
// review.
type LocationProposal struct {
	ID int64
	Location
	// Corrected is where a curator has moved the location to, but not added
	// it yet; the store does not keep it.
	Corrected  *Location
	EntryID    int64
	EntryTitle string
	EntryYear  int // 0 when unknown
	Wikidata   string
	// Located tells whether the entry has been given a location since.
	Located bool
}

// ItemsWithoutLocation returns the Wikidata items of the works that have no
// location: entries in the catalog, and proposed entries waiting for review.
func (s *Store) ItemsWithoutLocation(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT wikidata FROM entries WHERE wikidata IS NOT NULL AND discarded IS NULL
			AND NOT EXISTS (SELECT 1 FROM entry_locations l WHERE l.entry_id = entries.id)
		UNION
		SELECT wikidata FROM entry_proposals WHERE wikidata IS NOT NULL AND state = 'pending' AND locations = '[]'
		ORDER BY wikidata`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var items []string
	for rows.Next() {
		var item string
		if err := rows.Scan(&item); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// ProposeLocations suggests locations, by Wikidata item, for the works that
// have none. An entry's wait for review, leaving out those suggested
// before; a proposed entry, which waits for review itself, takes them as
// its own. It returns for how many works there was something new.
func (s *Store) ProposeLocations(ctx context.Context, found map[string][]Location) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	now := s.timestamp()
	works := 0
	for item, locations := range found {
		if len(locations) == 0 {
			continue
		}
		var added int64
		for _, l := range locations {
			res, err := tx.ExecContext(ctx, `
				INSERT INTO location_proposals (entry_id, state, latitude, longitude, created)
				SELECT id, 'pending', ?, ?, ? FROM entries WHERE wikidata = ? AND discarded IS NULL
					AND NOT EXISTS (SELECT 1 FROM entry_locations l WHERE l.entry_id = entries.id)
				ON CONFLICT DO NOTHING`, l.Latitude, l.Longitude, now, item)
			if err != nil {
				return 0, err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return 0, err
			}
			added += n
		}
		encoded, err := encodeLocations(locations)
		if err != nil {
			return 0, err
		}
		res, err := tx.ExecContext(ctx,
			`UPDATE entry_proposals SET locations = ? WHERE wikidata = ? AND state = 'pending' AND locations = '[]'`, encoded, item)
		if err != nil {
			return 0, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		if added+n > 0 {
			works++
		}
	}
	return works, tx.Commit()
}

const pendingLocations = ` FROM location_proposals p JOIN entries e ON e.id = p.entry_id
	WHERE p.state = 'pending' AND e.discarded IS NULL`

// PendingLocationProposals returns the suggested locations waiting for
// review, in the index's order.
func (s *Store) PendingLocationProposals(ctx context.Context) ([]LocationProposal, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT p.id, p.latitude, p.longitude, e.id, e.title, COALESCE(e.year, 0), COALESCE(e.wikidata, ''),
			EXISTS (SELECT 1 FROM entry_locations l WHERE l.entry_id = e.id)`+pendingLocations+`
		ORDER BY e.year IS NULL, e.year, e.title COLLATE NOCASE, e.id, p.id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var proposals []LocationProposal
	for rows.Next() {
		var p LocationProposal
		if err := rows.Scan(&p.ID, &p.Latitude, &p.Longitude, &p.EntryID, &p.EntryTitle, &p.EntryYear, &p.Wikidata, &p.Located); err != nil {
			return nil, err
		}
		proposals = append(proposals, p)
	}
	return proposals, rows.Err()
}

// PendingLocationCount counts the suggested locations waiting for review.
func (s *Store) PendingLocationCount(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*)`+pendingLocations).Scan(&n)
	return n, err
}

// ApproveLocationProposals adds suggested locations to their entries, those
// in corrected, by proposal, where they were moved to. All are added, or none
// when one was reviewed already (ErrNotPending).
func (s *Store) ApproveLocationProposals(ctx context.Context, ids []int64, corrected map[int64]Location) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	now := s.timestamp()
	for _, id := range ids {
		if err := reviewLocation(ctx, tx, id, "approved", now); err != nil {
			return err
		}
		// The proposal keeps what was suggested, so that it is not again.
		var latitude, longitude sql.NullFloat64
		if l, ok := corrected[id]; ok {
			latitude, longitude = sql.NullFloat64{Float64: l.Latitude, Valid: true}, sql.NullFloat64{Float64: l.Longitude, Valid: true}
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO entry_locations (entry_id, latitude, longitude, position)
			SELECT entry_id, COALESCE(?, latitude), COALESCE(?, longitude),
				(SELECT COALESCE(MAX(position) + 1, 0) FROM entry_locations l WHERE l.entry_id = p.entry_id)
			FROM location_proposals p WHERE id = ?
			ON CONFLICT DO NOTHING`, latitude, longitude, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE entries SET updated = ? WHERE id = (SELECT entry_id FROM location_proposals WHERE id = ?)`, now, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// RejectLocationProposal turns a suggested location down for good.
func (s *Store) RejectLocationProposal(ctx context.Context, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := reviewLocation(ctx, tx, id, "rejected", s.timestamp()); err != nil {
		return err
	}
	return tx.Commit()
}

func reviewLocation(ctx context.Context, tx *sql.Tx, id int64, state string, now int64) error {
	res, err := tx.ExecContext(ctx, `
		UPDATE location_proposals SET state = ?, reviewed = ? WHERE id = ? AND state = 'pending'
			AND EXISTS (SELECT 1 FROM entries e WHERE e.id = entry_id AND e.discarded IS NULL)`, state, now, id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrNotPending
	}
	return nil
}

// EntriesWithoutLocation returns the entries that have no location, in the
// index's order.
func (s *Store) EntriesWithoutLocation(ctx context.Context) ([]Entry, error) {
	return s.queryEntries(ctx, `SELECT `+entryColumns+` FROM entries
		WHERE discarded IS NULL AND NOT EXISTS (SELECT 1 FROM entry_locations l WHERE l.entry_id = entries.id)
		ORDER BY year IS NULL, year, title COLLATE NOCASE, id`)
}
