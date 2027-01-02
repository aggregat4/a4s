// Package store keeps a portal's entries, resources, proposals and changes
// in SQLite.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aggregat4/a4s/pkg/migrations"
	"github.com/aggregat4/a4s/pkg/sqlite"
)

var (
	// ErrNotFound is returned when a row does not exist.
	ErrNotFound = errors.New("not found")
	// ErrNotPending is returned when a proposal was already reviewed.
	ErrNotPending = errors.New("proposal was already reviewed")
	// ErrAlreadyKnown is returned when a source was already reviewed or
	// waits for review.
	ErrAlreadyKnown = errors.New("source was already reviewed or is waiting for review")
)

// Store is a portal's database.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

// Open opens or creates the database at path and brings its schema up to
// date. ":memory:" gives a database for tests. now gives the current time;
// nil means time.Now.
func Open(path string, now func() time.Time) (*Store, error) {
	db, err := sqlite.Open(path)
	if err != nil {
		return nil, err
	}
	if err := migrations.MigrateSchema(db, schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate database: %w", err)
	}
	if now == nil {
		now = time.Now
	}
	return &Store{db: db, now: now}, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) timestamp() int64 { return s.now().UTC().Unix() }

// Entry is a work in the catalog.
type Entry struct {
	ID      int64
	Slug    string
	Title   string
	Type    string
	Year    int // 0 when unknown
	Post    string
	Aliases []string
	// Locations are where the work is, its main one first.
	Locations []Location
	Wikidata  string // the Wikidata item, such as Q1655766; empty when unknown
	// Discarded is when a curator discarded the entry, and zero for one in
	// the catalog; DiscardReason says why.
	Discarded     time.Time
	DiscardReason string
	// MergedInto is the entry a discarded entry was merged into; 0 if none.
	MergedInto int64
	// Verified is when a curator confirmed the entry; zero while it is not.
	Verified time.Time
	Created  time.Time
	Updated  time.Time
}

// EntryInput is what a curator sets on an entry.
type EntryInput struct {
	Slug    string
	Title   string
	Type    string
	Year    int
	Post    string
	Aliases []string
	// Locations are where the work is, its main one first.
	Locations []Location
	// Wikidata is set when an entry is created from Wikidata; updates keep
	// the entry's item.
	Wikidata string
}

const entryColumns = `id, slug, title, type, COALESCE(year, 0), post, COALESCE(wikidata, ''), COALESCE(discarded, 0),
	discard_reason, COALESCE(merged_into, 0), COALESCE(verified, 0), created, updated`

func scanEntry(row interface{ Scan(...any) error }) (Entry, error) {
	var e Entry
	var discarded, verified, created, updated int64
	err := row.Scan(&e.ID, &e.Slug, &e.Title, &e.Type, &e.Year, &e.Post, &e.Wikidata, &discarded, &e.DiscardReason,
		&e.MergedInto, &verified, &created, &updated)
	if verified != 0 {
		e.Verified = time.Unix(verified, 0).UTC()
	}
	if discarded != 0 {
		e.Discarded = time.Unix(discarded, 0).UTC()
	}
	e.Created, e.Updated = time.Unix(created, 0).UTC(), time.Unix(updated, 0).UTC()
	return e, err
}

// IsDiscarded tells whether a curator discarded the entry.
func (e Entry) IsDiscarded() bool { return !e.Discarded.IsZero() }

func nullableText(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// setAliases replaces an entry's aliases, keeping their order and dropping
// repeats and the entry's own title.
func setAliases(ctx context.Context, tx *sql.Tx, entryID int64, title string, aliases []string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM entry_aliases WHERE entry_id = ?`, entryID); err != nil {
		return err
	}
	seen := map[string]bool{strings.ToLower(strings.TrimSpace(title)): true}
	position := 0
	for _, alias := range aliases {
		alias = strings.TrimSpace(alias)
		key := strings.ToLower(alias)
		if alias == "" || seen[key] {
			continue
		}
		seen[key] = true
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO entry_aliases (entry_id, name, position) VALUES (?, ?, ?)`, entryID, alias, position); err != nil {
			return err
		}
		position++
	}
	return nil
}

// loadAliases fills in the aliases of entries.
func (s *Store) loadAliases(ctx context.Context, entries []Entry) error {
	if len(entries) == 0 {
		return nil
	}
	index := make(map[int64]int, len(entries))
	for i, e := range entries {
		index[e.ID] = i
	}
	query := `SELECT entry_id, name FROM entry_aliases ORDER BY entry_id, position`
	var args []any
	if len(entries) == 1 {
		query = `SELECT entry_id, name FROM entry_aliases WHERE entry_id = ? ORDER BY position`
		args = append(args, entries[0].ID)
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return err
		}
		if i, ok := index[id]; ok {
			entries[i].Aliases = append(entries[i].Aliases, name)
		}
	}
	return rows.Err()
}

func nullableYear(year int) any {
	if year == 0 {
		return nil
	}
	return year
}

// CreateEntry adds a published entry and records it as a change.
func (s *Store) CreateEntry(ctx context.Context, in EntryInput) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	id, err := s.createEntry(ctx, tx, in, true)
	if err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// createEntry adds an entry, verified when a curator wrote it rather than
// approved a proposal for it.
func (s *Store) createEntry(ctx context.Context, tx *sql.Tx, in EntryInput, verified bool) (int64, error) {
	now := s.timestamp()
	var verifiedAt any
	if verified {
		verifiedAt = now
	}
	res, err := tx.ExecContext(ctx,
		`INSERT INTO entries (slug, title, type, year, post, wikidata, verified, created, updated)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		in.Slug, in.Title, in.Type, nullableYear(in.Year), in.Post, nullableText(in.Wikidata), verifiedAt, now, now)
	if err != nil {
		if in.Wikidata != "" && strings.Contains(err.Error(), "UNIQUE") {
			return 0, ErrAlreadyKnown
		}
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if err := setAliases(ctx, tx, id, in.Title, in.Aliases); err != nil {
		return 0, err
	}
	if err := setLocations(ctx, tx, id, in.Locations); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO changes (at, kind, entry_id, title) VALUES (?, 'entry_added', ?, ?)`,
		now, id, in.Title); err != nil {
		return 0, err
	}
	return id, nil
}

// UpdateEntry changes an entry and replaces its aliases and locations. The
// entry keeps its Wikidata item.
func (s *Store) UpdateEntry(ctx context.Context, id int64, in EntryInput) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx,
		`UPDATE entries SET slug = ?, title = ?, type = ?, year = ?, post = ?, updated = ? WHERE id = ?`,
		in.Slug, in.Title, in.Type, nullableYear(in.Year), in.Post, s.timestamp(), id)
	if err != nil {
		return err
	}
	if err := requireOneRow(res); err != nil {
		return err
	}
	if err := setAliases(ctx, tx, id, in.Title, in.Aliases); err != nil {
		return err
	}
	if err := setLocations(ctx, tx, id, in.Locations); err != nil {
		return err
	}
	return tx.Commit()
}

// Entry returns one entry.
func (s *Store) Entry(ctx context.Context, id int64) (Entry, error) {
	e, err := scanEntry(s.db.QueryRowContext(ctx, `SELECT `+entryColumns+` FROM entries WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Entry{}, ErrNotFound
	}
	if err != nil {
		return Entry{}, err
	}
	entries := []Entry{e}
	if err := s.loadAliases(ctx, entries); err != nil {
		return Entry{}, err
	}
	if err := s.loadLocations(ctx, entries); err != nil {
		return Entry{}, err
	}
	return entries[0], nil
}

// Entries returns every entry in the catalog with its aliases and locations,
// oldest year first, undated ones last. Discarded entries are left out.
func (s *Store) Entries(ctx context.Context) ([]Entry, error) {
	return s.entriesInFull(ctx, `discarded IS NULL`)
}

// DraftingCatalog returns every entry, discarded ones too, so that drafting
// can tell when a page is about a discarded entry.
func (s *Store) DraftingCatalog(ctx context.Context) ([]Entry, error) {
	return s.entriesInFull(ctx, `1`)
}

// DiscardedEntries returns the discarded entries, most recently discarded
// first.
func (s *Store) DiscardedEntries(ctx context.Context) ([]Entry, error) {
	return s.queryEntries(ctx, `SELECT `+entryColumns+` FROM entries WHERE discarded IS NOT NULL
		ORDER BY discarded DESC, id DESC`)
}

func (s *Store) entriesInFull(ctx context.Context, where string) ([]Entry, error) {
	entries, err := s.queryEntries(ctx, `SELECT `+entryColumns+` FROM entries WHERE `+where+`
		ORDER BY year IS NULL, year, title COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	// The store has one connection: the entries' rows are closed by now.
	if err := s.loadAliases(ctx, entries); err != nil {
		return nil, err
	}
	if err := s.loadLocations(ctx, entries); err != nil {
		return nil, err
	}
	return entries, nil
}

func (s *Store) queryEntries(ctx context.Context, query string, args ...any) ([]Entry, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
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

// Resource is a link published on an entry, with what its last check
// found.
type Resource struct {
	ID         int64
	EntryID    int64
	URL        string
	Title      string
	Annotation string
	LinkCheck
	Checked time.Time // zero before the first check
	// DraftedFrom says the link's annotation or its entry's post was
	// drafted from its page as it was then.
	DraftedFrom bool
}

// Dead tells whether the link died: it failed twice in a row.
func (r Resource) Dead() bool { return r.State == LinkDead }

// Href is where the public site sends a reader: the archived copy of a
// dead link when there is one, and the link otherwise.
func (r Resource) Href() string {
	if r.Dead() && r.ArchiveURL != "" {
		return r.ArchiveURL
	}
	return r.URL
}

const resourceColumns = `id, entry_id, url, title, annotation, COALESCE(checked, 0), check_state, check_note, failures,
	COALESCE(dead_since, 0), archive_url, (annotation_snapshot_id IS NOT NULL OR post_snapshot_id IS NOT NULL)`

func scanResource(row interface{ Scan(...any) error }) (Resource, error) {
	var r Resource
	var checked, deadSince int64
	err := row.Scan(&r.ID, &r.EntryID, &r.URL, &r.Title, &r.Annotation, &checked, &r.State, &r.Note, &r.Failures,
		&deadSince, &r.ArchiveURL, &r.DraftedFrom)
	if checked != 0 {
		r.Checked = time.Unix(checked, 0).UTC()
	}
	if deadSince != 0 {
		r.DeadSince = time.Unix(deadSince, 0).UTC()
	}
	return r, err
}

// LinkInput is what a curator sets on a link.
type LinkInput struct {
	URL        string
	Title      string
	Annotation string
}

// AddLink publishes a link at the end of an entry's resources and records
// it as a change.
func (s *Store) AddLink(ctx context.Context, entryID int64, in LinkInput) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	id, err := s.addLink(ctx, tx, entryID, in, 0)
	if err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// addLink publishes a link on an entry. snapshotID is the page its
// annotation was drafted from, 0 for one a curator wrote.
func (s *Store) addLink(ctx context.Context, tx *sql.Tx, entryID int64, in LinkInput, snapshotID int64) (int64, error) {
	var entryTitle string
	err := tx.QueryRowContext(ctx, `SELECT title FROM entries WHERE id = ?`, entryID).Scan(&entryTitle)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	now := s.timestamp()
	res, err := tx.ExecContext(ctx, `
		INSERT INTO resources (entry_id, kind, url, title, annotation, position, created, updated,
			annotation_snapshot_id, read_snapshot_id)
		VALUES (?, 'link', ?, ?, ?, (SELECT COALESCE(MAX(position), 0) + 1 FROM resources WHERE entry_id = ?), ?, ?, ?, ?)`,
		entryID, in.URL, in.Title, in.Annotation, entryID, now, now, nullableID(snapshotID), nullableID(snapshotID))
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	title := in.Title
	if title == "" {
		title = in.URL
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO changes (at, kind, entry_id, title, url, annotation) VALUES (?, 'link_added', ?, ?, ?, ?)`,
		now, entryID, title, in.URL, in.Annotation); err != nil {
		return 0, err
	}
	return id, nil
}

// Resources returns an entry's resources in their order.
func (s *Store) Resources(ctx context.Context, entryID int64) ([]Resource, error) {
	return s.resources(ctx, `SELECT `+resourceColumns+` FROM resources WHERE entry_id = ? ORDER BY position, id`, entryID)
}

func (s *Store) resources(ctx context.Context, query string, args ...any) ([]Resource, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var resources []Resource
	for rows.Next() {
		r, err := scanResource(rows)
		if err != nil {
			return nil, err
		}
		resources = append(resources, r)
	}
	return resources, rows.Err()
}

// Resource returns one resource.
func (s *Store) Resource(ctx context.Context, id int64) (Resource, error) {
	r, err := scanResource(s.db.QueryRowContext(ctx, `SELECT `+resourceColumns+` FROM resources WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Resource{}, ErrNotFound
	}
	return r, err
}

// UpdateLink changes a link.
func (s *Store) UpdateLink(ctx context.Context, id int64, in LinkInput) error {
	// A new address is checked afresh, and was not drafted from or read.
	res, err := s.db.ExecContext(ctx, `
		UPDATE resources SET title = ?1, annotation = ?2, updated = ?3,
			annotation_snapshot_id = CASE WHEN url = ?4 THEN annotation_snapshot_id END,
			post_snapshot_id = CASE WHEN url = ?4 THEN post_snapshot_id END,
			read_snapshot_id = CASE WHEN url = ?4 THEN read_snapshot_id END,
			checked = CASE WHEN url = ?4 THEN checked END,
			check_state = CASE WHEN url = ?4 THEN check_state ELSE '' END,
			check_note = CASE WHEN url = ?4 THEN check_note ELSE '' END,
			failures = CASE WHEN url = ?4 THEN failures ELSE 0 END,
			dead_since = CASE WHEN url = ?4 THEN dead_since END,
			archive_url = CASE WHEN url = ?4 THEN archive_url ELSE '' END,
			url = ?4
		WHERE id = ?5`,
		in.Title, in.Annotation, s.timestamp(), in.URL, id)
	if err != nil {
		return err
	}
	return requireOneRow(res)
}

// DeleteResource removes a resource from its entry.
func (s *Store) DeleteResource(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM resources WHERE id = ?`, id)
	if err != nil {
		return err
	}
	return requireOneRow(res)
}

// MoveResource swaps a resource with its neighbour before it (up) or after
// it. At either end it does nothing.
func (s *Store) MoveResource(ctx context.Context, id int64, up bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var entryID, position int64
	err = tx.QueryRowContext(ctx, `SELECT entry_id, position FROM resources WHERE id = ?`, id).Scan(&entryID, &position)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	query := `SELECT id, position FROM resources WHERE entry_id = ? AND position > ? ORDER BY position LIMIT 1`
	if up {
		query = `SELECT id, position FROM resources WHERE entry_id = ? AND position < ? ORDER BY position DESC LIMIT 1`
	}
	var otherID, otherPosition int64
	err = tx.QueryRowContext(ctx, query, entryID, position).Scan(&otherID, &otherPosition)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE resources SET position = ? WHERE id = ?`, otherPosition, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE resources SET position = ? WHERE id = ?`, position, otherID); err != nil {
		return err
	}
	return tx.Commit()
}

// Proposal is a suggested link waiting for review.
type Proposal struct {
	ID int64
	ProposalInput
	// ForNewEntry is the title of the pending entry proposal the link
	// waits for, if any.
	ForNewEntry string
	Created     time.Time
}

// ProposalInput is a suggested link and how it was made.
type ProposalInput struct {
	EntryID    int64 // 0 when no entry is suggested
	URL        string
	Title      string
	Annotation string
	SourceURL  string
	Excerpt    string
	// MadeBy is "curator" for a proposal added by hand and "model" for a
	// drafted one, which also records its snapshot, model, prompt
	// version, confidence ("high", "medium" or "low") and the reasons
	// for it.
	MadeBy        string
	SnapshotID    int64
	Model         string
	PromptVersion string
	Confidence    string
	Reason        string
	// FoundBy says how the portal found the source, such as a search;
	// empty when a curator submitted or added it.
	FoundBy string
	// EntryProposalID is the proposed entry the link is for, when its
	// work waits for review as a new entry.
	EntryProposalID int64
}

func nullableID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

// CreateProposal adds a pending proposal to add a link. It fails with
// ErrAlreadyKnown when the source was reviewed or waits for review or in a
// submission.
func (s *Store) CreateProposal(ctx context.Context, in ProposalInput) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	known, err := isKnown(ctx, tx, in.SourceURL)
	if err != nil {
		return 0, err
	}
	if known {
		return 0, ErrAlreadyKnown
	}
	res, err := tx.ExecContext(ctx, `
		INSERT INTO proposals (kind, state, entry_id, url, title, annotation, source_url, excerpt, made_by,
			snapshot_id, model, prompt_version, confidence, reason, created)
		VALUES ('add_link', 'pending', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		nullableID(in.EntryID), in.URL, in.Title, in.Annotation, in.SourceURL, in.Excerpt, in.MadeBy,
		nullableID(in.SnapshotID), in.Model, in.PromptVersion, in.Confidence, in.Reason, s.timestamp())
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// PendingProposals returns the proposals waiting for review, oldest first.
func (s *Store) PendingProposals(ctx context.Context) ([]Proposal, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, COALESCE(entry_id, 0), url, title, annotation, source_url, excerpt, made_by,
			COALESCE(snapshot_id, 0), model, prompt_version, confidence, reason, found_by, COALESCE(entry_proposal_id, 0),
			COALESCE((SELECT ep.title FROM entry_proposals ep WHERE ep.id = proposals.entry_proposal_id
			          AND ep.state = 'pending'), ''),
			created
		FROM proposals WHERE state = 'pending' ORDER BY created, id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var proposals []Proposal
	for rows.Next() {
		var p Proposal
		var created int64
		if err := rows.Scan(&p.ID, &p.EntryID, &p.URL, &p.Title, &p.Annotation, &p.SourceURL, &p.Excerpt, &p.MadeBy,
			&p.SnapshotID, &p.Model, &p.PromptVersion, &p.Confidence, &p.Reason, &p.FoundBy, &p.EntryProposalID,
			&p.ForNewEntry, &created); err != nil {
			return nil, err
		}
		p.Created = time.Unix(created, 0).UTC()
		proposals = append(proposals, p)
	}
	return proposals, rows.Err()
}

// ApproveProposal publishes a pending proposal's link on entryID, with the
// title and annotation the curator settled on, and records its source as
// reviewed. It returns the new resource's id.
func (s *Store) ApproveProposal(ctx context.Context, id, entryID int64, link LinkInput, pageImages bool) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	resourceID, err := s.approveProposal(ctx, tx, id, entryID, link, pageImages)
	if err != nil {
		return 0, err
	}
	return resourceID, tx.Commit()
}

// ApproveProposalAsNewEntry adds the entry a curator wrote for a pending
// proposal's link, which no entry fits, and publishes the link on it like
// ApproveProposal. It returns the new entry's id.
func (s *Store) ApproveProposalAsNewEntry(ctx context.Context, id int64, entry EntryInput, link LinkInput, pageImages bool) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := pendingSource(ctx, tx, id); err != nil {
		return 0, err
	}
	entryID, err := s.createEntry(ctx, tx, entry, true)
	if err != nil {
		return 0, err
	}
	if _, err := s.approveProposal(ctx, tx, id, entryID, link, pageImages); err != nil {
		return 0, err
	}
	return entryID, tx.Commit()
}

func (s *Store) approveProposal(ctx context.Context, tx *sql.Tx, id, entryID int64, link LinkInput, pageImages bool) (int64, error) {
	sourceURL, err := pendingSource(ctx, tx, id)
	if err != nil {
		return 0, err
	}
	var snapshotID int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(snapshot_id, 0) FROM proposals WHERE id = ?`, id).Scan(&snapshotID); err != nil {
		return 0, err
	}
	resourceID, err := s.addLink(ctx, tx, entryID, link, snapshotID)
	if err != nil {
		return 0, err
	}
	now := s.timestamp()
	if _, err := tx.ExecContext(ctx, `
		UPDATE proposals SET state = 'approved', entry_id = ?, url = ?, title = ?, annotation = ?, reviewed = ?, resource_id = ?
		WHERE id = ?`, entryID, link.URL, link.Title, link.Annotation, now, resourceID, id); err != nil {
		return 0, err
	}
	if err := markReviewed(ctx, tx, sourceURL, now); err != nil {
		return 0, err
	}
	if pageImages {
		if _, err := queueImageImport(ctx, tx, entryID, link.URL, now); err != nil {
			return 0, err
		}
	}
	return resourceID, nil
}

// RejectProposal rejects a pending proposal and records its source as
// reviewed.
func (s *Store) RejectProposal(ctx context.Context, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	sourceURL, err := pendingSource(ctx, tx, id)
	if err != nil {
		return err
	}
	now := s.timestamp()
	if _, err := tx.ExecContext(ctx, `UPDATE proposals SET state = 'rejected', reviewed = ? WHERE id = ?`, now, id); err != nil {
		return err
	}
	if err := markReviewed(ctx, tx, sourceURL, now); err != nil {
		return err
	}
	return tx.Commit()
}

func pendingSource(ctx context.Context, tx *sql.Tx, id int64) (string, error) {
	var state, sourceURL string
	err := tx.QueryRowContext(ctx, `SELECT state, source_url FROM proposals WHERE id = ?`, id).Scan(&state, &sourceURL)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if state != "pending" {
		return "", ErrNotPending
	}
	return sourceURL, nil
}

func markReviewed(ctx context.Context, tx *sql.Tx, sourceURL string, now int64) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO sources (url, reviewed) VALUES (?, ?) ON CONFLICT (url) DO NOTHING`, sourceURL, now)
	return err
}

// Change is something that was published.
type Change struct {
	ID         int64
	At         time.Time
	Kind       string // "entry_added", "link_added" or "image_published"
	EntryID    int64
	EntryTitle string
	EntrySlug  string
	Title      string
	URL        string
	Annotation string
	ImageID    int64 // of a published image; its title is the image's alt text
}

// RecentChanges returns the latest changes, newest first.
func (s *Store) RecentChanges(ctx context.Context, limit int) ([]Change, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT c.id, c.at, c.kind, c.entry_id, e.title, e.slug, c.title, c.url, c.annotation, COALESCE(c.image_id, 0)
		FROM changes c JOIN entries e ON e.id = c.entry_id
		LEFT JOIN images i ON i.id = c.image_id
		-- An image that is no longer published is no longer news, and
		-- nothing of a discarded entry is.
		WHERE e.discarded IS NULL AND (c.image_id IS NULL OR (i.published AND i.state = 'approved'))
		ORDER BY c.at DESC, c.id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var changes []Change
	for rows.Next() {
		var c Change
		var at int64
		if err := rows.Scan(&c.ID, &at, &c.Kind, &c.EntryID, &c.EntryTitle, &c.EntrySlug, &c.Title, &c.URL, &c.Annotation, &c.ImageID); err != nil {
			return nil, err
		}
		c.At = time.Unix(at, 0).UTC()
		changes = append(changes, c)
	}
	return changes, rows.Err()
}

func requireOneRow(res sql.Result) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
