package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// The states of a link's check.
const (
	LinkOK        = "ok"
	LinkFailing   = "failing"
	LinkDead      = "dead"
	LinkRefused   = "refused"
	LinkUnchecked = "unchecked"
)

// LinkCheck is what checking a link found.
type LinkCheck struct {
	State string
	// Note says what the site answered, such as "answered 404 Not Found".
	Note string
	// Failures counts the checks in a row that failed.
	Failures  int
	DeadSince time.Time // zero unless dead
	// ArchiveURL is an archived copy of the page, looked for when it died.
	ArchiveURL string
}

// DueLink returns the link to check next: one never checked, one that
// failed once and was checked more than retry ago, or one checked more
// than every ago. Links of discarded entries are left alone. It returns
// false when none is due.
func (s *Store) DueLink(ctx context.Context, every, retry time.Duration) (Resource, bool, error) {
	now := s.now()
	r, err := scanResource(s.db.QueryRowContext(ctx, `
		SELECT `+resourceColumns+` FROM resources
		WHERE entry_id IN (SELECT id FROM entries WHERE discarded IS NULL)
		  AND (checked IS NULL
		       OR (check_state = 'failing' AND checked <= ?)
		       OR checked <= ?)
		ORDER BY checked IS NOT NULL, checked, id LIMIT 1`,
		now.Add(-retry).Unix(), now.Add(-every).Unix()))
	if errors.Is(err, sql.ErrNoRows) {
		return Resource{}, false, nil
	}
	return r, err == nil, err
}

// RecordLinkCheck keeps what checking a link found, unless a curator
// changed its address meanwhile. A link found dead without a DeadSince is
// dead since now.
func (s *Store) RecordLinkCheck(ctx context.Context, id int64, url string, check LinkCheck) error {
	var deadSince any
	switch {
	case check.State != LinkDead:
	case check.DeadSince.IsZero():
		deadSince = s.timestamp()
	default:
		deadSince = check.DeadSince.Unix()
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE resources SET checked = ?, check_state = ?, check_note = ?, failures = ?, dead_since = ?, archive_url = ?
		WHERE id = ? AND url = ?`,
		s.timestamp(), check.State, check.Note, check.Failures, deadSince, check.ArchiveURL, id, url)
	return err
}

// DeadLink is a dead link with the entry it belongs to.
type DeadLink struct {
	Resource
	EntryTitle string
}

// DeadLinks returns the dead links of the catalog's entries, longest dead
// first.
func (s *Store) DeadLinks(ctx context.Context) ([]DeadLink, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+resourceColumns+`, (SELECT title FROM entries e WHERE e.id = resources.entry_id)
		FROM resources
		WHERE check_state = 'dead' AND entry_id IN (SELECT id FROM entries WHERE discarded IS NULL)
		ORDER BY dead_since, id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var links []DeadLink
	for rows.Next() {
		var title string
		r, err := scanResource(withExtra{rows, []any{&title}})
		if err != nil {
			return nil, err
		}
		links = append(links, DeadLink{Resource: r, EntryTitle: title})
	}
	return links, rows.Err()
}

// withExtra scans a row's last columns, after those its caller asks for,
// into extra.
type withExtra struct {
	row   interface{ Scan(...any) error }
	extra []any
}

func (w withExtra) Scan(dest ...any) error { return w.row.Scan(append(dest, w.extra...)...) }
