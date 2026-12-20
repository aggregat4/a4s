package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// Research is a model's précis of what an entry's pages say about it: what
// they agree on, where they disagree with the entry, and what it lacks.
// It is kept, with the pages it was written from, so that it stays clear
// why an entry was confirmed, corrected or discarded.
type Research struct {
	ID      int64
	EntryID int64
	State   string // "queued", "working", "done" or "failed"
	Error   string
	// Precis is Markdown; [n] cites the nth of Sources.
	Precis string
	// Status is whether the work was "built", "demolished" or "unbuilt",
	// or "unknown"; empty before the research is done.
	Status        string
	Corrections   []Correction
	Model         string
	PromptVersion string
	// Applied is when a curator applied corrections; zero if never.
	Applied time.Time
	Sources []ResearchSource
	Created time.Time
	Updated time.Time
}

// Done tells whether the research has a précis.
func (r Research) Done() bool { return r.State == "done" }

// Busy tells whether the research waits or is under way.
func (r Research) Busy() bool { return r.State == "queued" || r.State == "working" }

// Correction is a change to an entry's field that its pages suggest.
type Correction struct {
	Field   string `json:"field"` // "title", "year" or "type"
	Value   string `json:"value"`
	Reason  string `json:"reason"`
	Sources []int  `json:"sources"` // the positions of the pages that say so
}

// ResearchSource is a page research read, numbered from 1 as the précis
// cites it.
type ResearchSource struct {
	Position   int
	SnapshotID int64
	URL        string
	Title      string
	Fetched    time.Time // when research read it
	// Changed says the page differs from when its link was drafted.
	Changed bool
}

// PageRead is a page read for curation: a snapshot taken now, or, with
// SnapshotID set, one kept from before, as when the page could not be read
// now.
type PageRead struct {
	Snapshot   Snapshot
	SnapshotID int64
	Changed    bool
}

// ResearchResult is what finished research found.
type ResearchResult struct {
	Precis        string
	Status        string
	Corrections   []Correction
	Model         string
	PromptVersion string
	Reads         []PageRead
}

// LinkPage is a published link of an entry with the page its annotation
// was drafted from, if one was kept.
type LinkPage struct {
	ResourceID int64
	URL        string
	Title      string
	Annotation string
	// Drafted is the kept page, with DraftedID its id; nil when none was
	// kept, as for a link a curator added by hand.
	Drafted   *Snapshot
	DraftedID int64
	// Read is the page as last read, with ReadID its id; nil when it was
	// never read.
	Read   *Snapshot
	ReadID int64
}

const researchColumns = `id, entry_id, state, error, precis, status, corrections, model, prompt_version,
	COALESCE(applied, 0), created, updated`

func scanResearch(row interface{ Scan(...any) error }) (Research, error) {
	var r Research
	var corrections string
	var applied, created, updated int64
	err := row.Scan(&r.ID, &r.EntryID, &r.State, &r.Error, &r.Precis, &r.Status, &corrections, &r.Model,
		&r.PromptVersion, &applied, &created, &updated)
	if err != nil {
		return Research{}, err
	}
	if err := json.Unmarshal([]byte(corrections), &r.Corrections); err != nil {
		return Research{}, err
	}
	if applied != 0 {
		r.Applied = time.Unix(applied, 0).UTC()
	}
	r.Created = time.Unix(created, 0).UTC()
	r.Updated = time.Unix(updated, 0).UTC()
	return r, nil
}

// QueueResearch asks for research on an entry. It fails with
// ErrAlreadyKnown while research on it waits or is under way, and with
// ErrNotFound when there is no such entry or it is discarded.
func (s *Store) QueueResearch(ctx context.Context, entryID int64) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var live, busy bool
	if err := tx.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM entries WHERE id = ? AND discarded IS NULL),
		       EXISTS (SELECT 1 FROM research WHERE entry_id = ? AND state IN ('queued', 'working'))`,
		entryID, entryID).Scan(&live, &busy); err != nil {
		return 0, err
	}
	if !live {
		return 0, ErrNotFound
	}
	if busy {
		return 0, ErrAlreadyKnown
	}
	now := s.timestamp()
	res, err := tx.ExecContext(ctx,
		`INSERT INTO research (entry_id, state, created, updated) VALUES (?, 'queued', ?, ?)`, entryID, now, now)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// LatestResearch returns each entry's latest research, without its pages,
// by entry.
func (s *Store) LatestResearch(ctx context.Context) (map[int64]*Research, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+researchColumns+` FROM research
		WHERE id IN (SELECT MAX(id) FROM research GROUP BY entry_id)`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	latest := map[int64]*Research{}
	for rows.Next() {
		r, err := scanResearch(rows)
		if err != nil {
			return nil, err
		}
		latest[r.EntryID] = &r
	}
	return latest, rows.Err()
}

// ClaimResearch marks the oldest queued research as under way. It returns
// false when none is queued.
func (s *Store) ClaimResearch(ctx context.Context) (Research, bool, error) {
	r, err := scanResearch(s.db.QueryRowContext(ctx, `
		UPDATE research SET state = 'working', updated = ?
		WHERE id = (SELECT id FROM research WHERE state = 'queued' ORDER BY id LIMIT 1)
		RETURNING `+researchColumns, s.timestamp()))
	if errors.Is(err, sql.ErrNoRows) {
		return Research{}, false, nil
	}
	return r, err == nil, err
}

// FinishResearch keeps a précis with the pages it was written from.
func (s *Store) FinishResearch(ctx context.Context, id int64, result ResearchResult) error {
	corrections, err := json.Marshal(nonNil(result.Corrections))
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var entryID int64
	if err := tx.QueryRowContext(ctx, `SELECT entry_id FROM research WHERE id = ?`, id).Scan(&entryID); err != nil {
		return err
	}
	for i, read := range result.Reads {
		snapshotID, err := keepRead(ctx, tx, entryID, read)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO research_sources (research_id, position, snapshot_id, changed, read) VALUES (?, ?, ?, ?, ?)`,
			id, i+1, snapshotID, read.Changed, read.Snapshot.Fetched.UTC().Unix()); err != nil {
			return err
		}
	}
	res, err := tx.ExecContext(ctx, `
		UPDATE research SET state = 'done', error = '', precis = ?, status = ?, corrections = ?, model = ?,
			prompt_version = ?, updated = ?
		WHERE id = ? AND state = 'working'`,
		result.Precis, result.Status, string(corrections), result.Model, result.PromptVersion, s.timestamp(), id)
	if err != nil {
		return err
	}
	if err := requireOneRow(res); err != nil {
		return err
	}
	return tx.Commit()
}

func nonNil(c []Correction) []Correction {
	if c == nil {
		return []Correction{}
	}
	return c
}

// FailResearch records why research failed.
func (s *Store) FailResearch(ctx context.Context, id int64, reason string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE research SET state = 'failed', error = ?, updated = ? WHERE id = ?`, reason, s.timestamp(), id)
	if err != nil {
		return err
	}
	return requireOneRow(res)
}

// EntryResearch returns an entry's research, newest first, with the pages
// each précis was written from.
func (s *Store) EntryResearch(ctx context.Context, entryID int64) ([]Research, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+researchColumns+` FROM research WHERE entry_id = ? ORDER BY id DESC`, entryID)
	if err != nil {
		return nil, err
	}
	var all []Research
	for rows.Next() {
		r, err := scanResearch(rows)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		all = append(all, r)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for i := range all {
		if all[i].Sources, err = s.researchSources(ctx, all[i].ID); err != nil {
			return nil, err
		}
	}
	return all, nil
}

// ResearchByID returns one research with its pages.
func (s *Store) ResearchByID(ctx context.Context, id int64) (Research, error) {
	r, err := scanResearch(s.db.QueryRowContext(ctx, `SELECT `+researchColumns+` FROM research WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Research{}, ErrNotFound
	}
	if err != nil {
		return Research{}, err
	}
	r.Sources, err = s.researchSources(ctx, id)
	return r, err
}

func (s *Store) researchSources(ctx context.Context, id int64) ([]ResearchSource, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT rs.position, rs.snapshot_id, sn.final_url, sn.title, COALESCE(rs.read, sn.fetched), rs.changed
		FROM research_sources rs JOIN snapshots sn ON sn.id = rs.snapshot_id
		WHERE rs.research_id = ? ORDER BY rs.position`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var sources []ResearchSource
	for rows.Next() {
		var src ResearchSource
		var fetched int64
		if err := rows.Scan(&src.Position, &src.SnapshotID, &src.URL, &src.Title, &fetched, &src.Changed); err != nil {
			return nil, err
		}
		src.Fetched = time.Unix(fetched, 0).UTC()
		sources = append(sources, src)
	}
	return sources, rows.Err()
}

// ResearchSnapshots returns the pages a précis was written from, in the
// order it cites them.
func (s *Store) ResearchSnapshots(ctx context.Context, id int64) ([]PageRead, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT sn.id, `+snapshotColumns+`
		FROM research_sources rs JOIN snapshots sn ON sn.id = rs.snapshot_id
		WHERE rs.research_id = ? ORDER BY rs.position`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var all []PageRead
	for rows.Next() {
		var read PageRead
		var fetched int64
		sn := &read.Snapshot
		if err := rows.Scan(&read.SnapshotID, &sn.URL, &sn.FinalURL, &fetched, &sn.ContentType, &sn.Title, &sn.Text,
			&sn.SHA256); err != nil {
			return nil, err
		}
		sn.Fetched = time.Unix(fetched, 0).UTC()
		all = append(all, read)
	}
	return all, rows.Err()
}

// LinkPages returns an entry's published links with the page each was
// drafted from and the page as last read, where they were kept.
func (s *Store) LinkPages(ctx context.Context, entryID int64) ([]LinkPage, error) {
	return s.linkPages(ctx, `r.entry_id = ?`, entryID)
}

// LinkPageOf returns one link with its pages.
func (s *Store) LinkPageOf(ctx context.Context, resourceID int64) (LinkPage, error) {
	links, err := s.linkPages(ctx, `r.id = ?`, resourceID)
	if err != nil {
		return LinkPage{}, err
	}
	if len(links) == 0 {
		return LinkPage{}, ErrNotFound
	}
	return links[0], nil
}

func (s *Store) linkPages(ctx context.Context, where string, arg int64) ([]LinkPage, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT r.id, r.url, r.title, r.annotation,
		       COALESCE(d.id, 0), COALESCE(d.url, ''), COALESCE(d.final_url, ''), COALESCE(d.fetched, 0),
		       COALESCE(d.content_type, ''), COALESCE(d.title, ''), COALESCE(d.text, ''), COALESCE(d.sha256, ''),
		       COALESCE(n.id, 0), COALESCE(n.url, ''), COALESCE(n.final_url, ''), COALESCE(n.fetched, 0),
		       COALESCE(n.content_type, ''), COALESCE(n.title, ''), COALESCE(n.text, ''), COALESCE(n.sha256, '')
		FROM resources r
		LEFT JOIN snapshots d ON d.id = r.annotation_snapshot_id
		LEFT JOIN snapshots n ON n.id = r.read_snapshot_id
		WHERE `+where+` ORDER BY r.position, r.id`, arg)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var links []LinkPage
	for rows.Next() {
		var l LinkPage
		var d, n Snapshot
		var dFetched, nFetched int64
		if err := rows.Scan(&l.ResourceID, &l.URL, &l.Title, &l.Annotation,
			&l.DraftedID, &d.URL, &d.FinalURL, &dFetched, &d.ContentType, &d.Title, &d.Text, &d.SHA256,
			&l.ReadID, &n.URL, &n.FinalURL, &nFetched, &n.ContentType, &n.Title, &n.Text, &n.SHA256); err != nil {
			return nil, err
		}
		if l.DraftedID != 0 {
			d.Fetched = time.Unix(dFetched, 0).UTC()
			l.Drafted = &d
		}
		if l.ReadID != 0 {
			n.Fetched = time.Unix(nFetched, 0).UTC()
			l.Read = &n
		}
		links = append(links, l)
	}
	return links, rows.Err()
}

// MarkCorrectionsApplied records that a curator applied research's
// corrections.
func (s *Store) MarkCorrectionsApplied(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE research SET applied = ? WHERE id = ? AND state = 'done'`, s.timestamp(), id)
	if err != nil {
		return err
	}
	return requireOneRow(res)
}

// ValidStatus tells whether status is one research may give.
func ValidStatus(status string) bool {
	switch strings.TrimSpace(status) {
	case "built", "demolished", "unbuilt", "unknown":
		return true
	}
	return false
}
