package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Kinds of search run.
const (
	SearchMonitor = "monitor"
	SearchFind    = "find"
)

// SearchRun is a search for pages: monitoring, or "Find sources" for one
// entry.
type SearchRun struct {
	ID       int64
	Kind     string // SearchMonitor or SearchFind
	EntryID  int64  // the entry a find is for
	State    string // "queued", "working", "done" or "failed"
	Searches int    // queries and feeds read
	Found    int    // addresses found, before dropping known ones
	Queued   int    // pages queued for drafting
	Dropped  int    // of those, pages drafting found off topic
	// Unreadable are the queued pages that could not be read.
	Unreadable int
	Error      string
	Created    time.Time
	Updated    time.Time
}

const searchRunColumns = `id, kind, COALESCE(entry_id, 0), state, searches, found, queued, dropped, unreadable, error, created, updated`

func scanSearchRun(row interface{ Scan(...any) error }) (SearchRun, error) {
	var run SearchRun
	var created, updated int64
	err := row.Scan(&run.ID, &run.Kind, &run.EntryID, &run.State, &run.Searches, &run.Found, &run.Queued,
		&run.Dropped, &run.Unreadable, &run.Error, &created, &updated)
	run.Created = time.Unix(created, 0).UTC()
	run.Updated = time.Unix(updated, 0).UTC()
	return run, err
}

// QueueSearchRun asks for a search: monitoring when entryID is 0, else
// "Find sources" for the entry. It fails with ErrAlreadyKnown while the
// same search is queued or under way.
func (s *Store) QueueSearchRun(ctx context.Context, kind string, entryID int64) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var busy bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM search_runs
		WHERE kind = ? AND COALESCE(entry_id, 0) = ? AND state IN ('queued', 'working'))`, kind, entryID).Scan(&busy); err != nil {
		return 0, err
	}
	if busy {
		return 0, ErrAlreadyKnown
	}
	now := s.timestamp()
	res, err := tx.ExecContext(ctx,
		`INSERT INTO search_runs (kind, entry_id, state, created, updated) VALUES (?, ?, 'queued', ?, ?)`,
		kind, nullableID(entryID), now, now)
	if err != nil {
		if strings.Contains(err.Error(), "FOREIGN KEY") {
			return 0, ErrNotFound
		}
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// QueueMonitorIfDue queues monitoring when none is queued or under way and
// the last run started at least every ago. It tells whether it queued one.
func (s *Store) QueueMonitorIfDue(ctx context.Context, every time.Duration) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	now := s.timestamp()
	var due bool
	if err := tx.QueryRowContext(ctx, `
		SELECT NOT EXISTS (SELECT 1 FROM search_runs WHERE kind = 'monitor'
			AND (state IN ('queued', 'working') OR created > ?))`,
		now-int64(every/time.Second)).Scan(&due); err != nil {
		return false, err
	}
	if !due {
		return false, nil
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO search_runs (kind, state, created, updated) VALUES ('monitor', 'queued', ?, ?)`, now, now); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// ClaimSearchRun marks the oldest queued search as under way. It returns
// false when none is queued.
func (s *Store) ClaimSearchRun(ctx context.Context) (SearchRun, bool, error) {
	run, err := scanSearchRun(s.db.QueryRowContext(ctx, `
		UPDATE search_runs SET state = 'working', updated = ?
		WHERE id = (SELECT id FROM search_runs WHERE state = 'queued' ORDER BY id LIMIT 1)
		RETURNING `+searchRunColumns, s.timestamp()))
	if errors.Is(err, sql.ErrNoRows) {
		return SearchRun{}, false, nil
	}
	return run, err == nil, err
}

// FinishSearchRun records what a search did, and why some of it failed,
// if it did.
func (s *Store) FinishSearchRun(ctx context.Context, id int64, searches, found, queued int, note string) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE search_runs SET state = 'done', searches = ?, found = ?, queued = ?, error = ?, updated = ?
		WHERE id = ?`, searches, found, queued, note, s.timestamp(), id)
	if err != nil {
		return err
	}
	return requireOneRow(res)
}

// FailSearchRun records why a search failed.
func (s *Store) FailSearchRun(ctx context.Context, id int64, reason string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE search_runs SET state = 'failed', error = ?, updated = ? WHERE id = ?`, reason, s.timestamp(), id)
	if err != nil {
		return err
	}
	return requireOneRow(res)
}

// SearchRuns returns the latest searches of a kind, newest first: for one
// entry when entryID is set.
func (s *Store) SearchRuns(ctx context.Context, kind string, entryID int64, limit int) ([]SearchRun, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+searchRunColumns+` FROM search_runs
		WHERE kind = ? AND (? = 0 OR entry_id = ?) ORDER BY id DESC LIMIT ?`, kind, entryID, entryID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var runs []SearchRun
	for rows.Next() {
		run, err := scanSearchRun(rows)
		if err != nil {
			return nil, err
		}
		runs = append(runs, run)
	}
	return runs, rows.Err()
}

// Found is a page a search found.
type Found struct {
	URL     string
	FoundBy string // such as `search "Tadao Ando"`
}

// QueueFound queues the pages a search found for drafting, best first,
// leaving out those reviewed, waiting or queued already, and stopping at
// max. It returns how many it queued.
func (s *Store) QueueFound(ctx context.Context, runID int64, found []Found, max int) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	now := s.timestamp()
	queued := 0
	for _, f := range found {
		if queued >= max {
			break
		}
		known, err := isKnown(ctx, tx, f.URL)
		if err != nil {
			return 0, err
		}
		if !known {
			err = tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM skipped_pages WHERE url = ?)`, f.URL).Scan(&known)
			if err != nil {
				return 0, err
			}
		}
		if known {
			continue
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO submissions (url, state, found_by, run_id, created, updated) VALUES (?, 'queued', ?, ?, ?, ?)`,
			f.URL, f.FoundBy, runID, now, now); err != nil {
			return 0, err
		}
		queued++
	}
	return queued, tx.Commit()
}

// DropSubmission ends a found page that drafting judged off topic: it
// leaves the inbox alone, is counted on its search, and is skipped, so
// that no search queues it again while a curator may still submit it.
func (s *Store) DropSubmission(ctx context.Context, id int64, reason string) error {
	return s.setAside(ctx, id, "off_topic", "Off topic: "+reason, true)
}

// SetAsideUnreadable ends a found page that could not be read: it leaves
// the inbox alone, is counted on its search and listed with
// UnreadablePages. When reading it again would not mend it (lasting), it is
// skipped like an off-topic page; otherwise a later search may find it
// again.
func (s *Store) SetAsideUnreadable(ctx context.Context, id int64, reason string, lasting bool) error {
	return s.setAside(ctx, id, "unreadable", reason, lasting)
}

func (s *Store) setAside(ctx context.Context, id int64, why, reason string, skip bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var url string
	var runID int64
	now := s.timestamp()
	err = tx.QueryRowContext(ctx, `
		UPDATE submissions SET state = 'done', set_aside = ?, error = ?, updated = ?
		WHERE id = ? AND state = 'working' AND found_by != ''
		RETURNING url, COALESCE(run_id, 0)`, why, reason, now, id).Scan(&url, &runID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if skip {
		if err := skipPage(ctx, tx, url, now); err != nil {
			return err
		}
	}
	if runID != 0 {
		counter := `UPDATE search_runs SET dropped = dropped + 1 WHERE id = ?`
		if why == "unreadable" {
			counter = `UPDATE search_runs SET unreadable = unreadable + 1 WHERE id = ?`
		}
		if _, err := tx.ExecContext(ctx, counter, runID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// UnreadablePages returns the found pages most recently set aside because
// they could not be read, latest first.
func (s *Store) UnreadablePages(ctx context.Context, limit int) ([]Submission, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, url, state, error, created, updated, found_by FROM submissions
		WHERE set_aside = 'unreadable' ORDER BY updated DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var subs []Submission
	for rows.Next() {
		var sub Submission
		var created, updated int64
		if err := rows.Scan(&sub.ID, &sub.URL, &sub.State, &sub.Error, &created, &updated, &sub.FoundBy); err != nil {
			return nil, err
		}
		sub.Created = time.Unix(created, 0).UTC()
		sub.Updated = time.Unix(updated, 0).UTC()
		subs = append(subs, sub)
	}
	return subs, rows.Err()
}

// skipPage records a found page that searches leave out.
func skipPage(ctx context.Context, tx *sql.Tx, url string, now int64) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO skipped_pages (url, skipped) VALUES (?, ?) ON CONFLICT (url) DO NOTHING`, url, now)
	return err
}
