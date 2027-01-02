package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// EntryProposal is a suggested new entry waiting for review.
type EntryProposal struct {
	ID int64
	EntryProposalInput
	Created time.Time
}

// EntryProposalInput is a suggested entry, how it was found, and, for one
// drafted from a source, the link that would be its first.
type EntryProposalInput struct {
	Title    string
	Type     string
	Year     int
	Aliases  []string
	Wikidata string
	// Locations are where the work is, as far as Wikidata knows.
	Locations []Location
	// ImageURL is the entry's picture on Wikimedia Commons, if Wikidata
	// names one, or its category there.
	ImageURL string

	// The link, empty for a seeded entry.
	URL        string
	LinkTitle  string
	Annotation string

	SourceURL string
	Excerpt   string
	// MadeBy is "seed" for an entry from Wikidata, FromCommons for one from
	// Wikimedia Commons, and "model" for one drafted from a source; drafted ones also record their snapshot,
	// model, prompt version, confidence and reasons.
	MadeBy        string
	SnapshotID    int64
	Model         string
	PromptVersion string
	Confidence    string
	Reason        string
	FoundBy       string
}

// Aliases are stored one per line.
func joinAliases(aliases []string) string { return strings.Join(aliases, "\n") }

func splitAliases(stored string) []string {
	if stored == "" {
		return nil
	}
	return strings.Split(stored, "\n")
}

func insertEntryProposal(ctx context.Context, tx *sql.Tx, in EntryProposalInput, now int64) (int64, error) {
	locations, err := encodeLocations(in.Locations)
	if err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, `
		INSERT INTO entry_proposals (state, made_by, title, type, year, aliases, locations, wikidata, image_url, url, link_title,
			annotation, source_url, excerpt, snapshot_id, model, prompt_version, confidence, reason, found_by, created)
		VALUES ('pending', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		in.MadeBy, in.Title, in.Type, nullableYear(in.Year), joinAliases(in.Aliases), locations, nullableText(in.Wikidata), in.ImageURL,
		in.URL, in.LinkTitle, in.Annotation, in.SourceURL, in.Excerpt, nullableID(in.SnapshotID),
		in.Model, in.PromptVersion, in.Confidence, in.Reason, in.FoundBy, now)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// ProposeEntries adds seeded entry proposals, skipping each whose Wikidata
// item an entry or an earlier proposal already has, whether that proposal
// was approved, rejected or still waits. It returns how many it added.
func (s *Store) ProposeEntries(ctx context.Context, proposals []EntryProposalInput) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	now := s.timestamp()
	added := 0
	for _, in := range proposals {
		if in.Wikidata == "" {
			return 0, errors.New("store: a seeded entry needs its Wikidata item")
		}
		var known bool
		if err := tx.QueryRowContext(ctx, `
			SELECT EXISTS (SELECT 1 FROM entries WHERE wikidata = ?)
			    OR EXISTS (SELECT 1 FROM entry_proposals WHERE wikidata = ?)`,
			in.Wikidata, in.Wikidata).Scan(&known); err != nil {
			return 0, err
		}
		if known {
			continue
		}
		if _, err := insertEntryProposal(ctx, tx, in, now); err != nil {
			return 0, err
		}
		added++
	}
	return added, tx.Commit()
}

// ProposeCommonsWorks adds proposals for works from Wikimedia Commons that
// are neither an entry nor were proposed before, by their Wikidata item,
// their category or a name. An entry without images that is one of the works
// gets its category searched for some, once. It returns how many works it
// proposed, and for how many entries it looks for images.
func (s *Store) ProposeCommonsWorks(ctx context.Context, works []EntryProposalInput) (proposed, pictured int, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = tx.Rollback() }()
	known, err := knownWorks(ctx, tx)
	if err != nil {
		return 0, 0, err
	}
	now := s.timestamp()
	for _, in := range works {
		work := known.find(in)
		if work == nil {
			if _, err := insertEntryProposal(ctx, tx, in, now); err != nil {
				return 0, 0, err
			}
			known.add(&knownWork{wikidata: in.Wikidata}, in.SourceURL, append([]string{in.Title}, in.Aliases...))
			proposed++
			continue
		}
		if work.entryID == 0 || in.ImageURL == "" {
			continue
		}
		var done bool
		if err := tx.QueryRowContext(ctx, `
			SELECT EXISTS (SELECT 1 FROM images WHERE entry_id = ?)
			    OR EXISTS (SELECT 1 FROM image_imports WHERE entry_id = ? AND url = ?)`,
			work.entryID, work.entryID, in.ImageURL).Scan(&done); err != nil {
			return 0, 0, err
		}
		if !done {
			if _, err := queueImageImport(ctx, tx, work.entryID, in.ImageURL, now); err != nil {
				return 0, 0, err
			}
			pictured++
		}
	}
	return proposed, pictured, tx.Commit()
}

// knownWork is an entry, or a work that was proposed as one.
type knownWork struct {
	entryID  int64 // 0 for a discarded entry and a proposal
	wikidata string
}

// workIndex finds works by what they have in common with another.
type workIndex struct {
	byItem, bySource map[string]*knownWork
	byName           map[string][]*knownWork
}

func (x *workIndex) add(w *knownWork, source string, names []string) {
	if w.wikidata != "" && x.byItem[w.wikidata] == nil {
		x.byItem[w.wikidata] = w
	}
	if source != "" && x.bySource[source] == nil {
		x.bySource[source] = w
	}
	for _, name := range names {
		if key := NameKey(name); key != "" {
			x.byName[key] = append(x.byName[key], w)
		}
	}
}

// find returns the known work that in is, an entry if there is one, or nil.
// Two works with a name in common are different when Wikidata has an item for
// each.
func (x *workIndex) find(in EntryProposalInput) *knownWork {
	var same []*knownWork
	if w := x.byItem[in.Wikidata]; w != nil {
		same = append(same, w)
	}
	for _, name := range append([]string{in.Title}, in.Aliases...) {
		for _, w := range x.byName[NameKey(name)] {
			if w.wikidata == "" || in.Wikidata == "" {
				same = append(same, w)
			}
		}
	}
	if w := x.bySource[in.SourceURL]; w != nil {
		same = append(same, w)
	}
	for _, w := range same {
		if w.entryID != 0 {
			return w
		}
	}
	if len(same) > 0 {
		return same[0]
	}
	return nil
}

// knownWorks reads the entries, then the discarded ones, then the
// proposals, so that a work is found as the first of these it is.
func knownWorks(ctx context.Context, tx *sql.Tx) (*workIndex, error) {
	index := &workIndex{byItem: map[string]*knownWork{}, bySource: map[string]*knownWork{}, byName: map[string][]*knownWork{}}
	rows, err := tx.QueryContext(ctx, `
		SELECT 0 AS rank, id, id, COALESCE(wikidata, ''), '', title || char(10) || COALESCE(
			(SELECT group_concat(name, char(10)) FROM entry_aliases WHERE entry_id = entries.id), '')
			FROM entries WHERE discarded IS NULL
		UNION ALL SELECT 1, id, 0, COALESCE(wikidata, ''), '', title || char(10) || COALESCE(
			(SELECT group_concat(name, char(10)) FROM entry_aliases WHERE entry_id = entries.id), '')
			FROM entries WHERE discarded IS NOT NULL
		UNION ALL SELECT 2, id, 0, COALESCE(wikidata, ''), source_url, title || char(10) || aliases FROM entry_proposals
		ORDER BY rank, 2`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var rank int
		var id int64
		var w knownWork
		var source, names string
		if err := rows.Scan(&rank, &id, &w.entryID, &w.wikidata, &source, &names); err != nil {
			return nil, err
		}
		index.add(&w, source, strings.Split(names, "\n"))
	}
	return index, rows.Err()
}

// PendingEntryProposals returns the entry proposals waiting for review:
// those drafted from a source first, then seeded ones by year.
func (s *Store) PendingEntryProposals(ctx context.Context) ([]EntryProposal, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, made_by, title, type, COALESCE(year, 0), aliases, locations, COALESCE(wikidata, ''), image_url, url, link_title, annotation,
			source_url, excerpt, COALESCE(snapshot_id, 0), model, prompt_version, confidence, reason, found_by, created
		FROM entry_proposals WHERE state = 'pending'
		ORDER BY made_by IN ('seed', 'commons'), year IS NULL, year, title COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var proposals []EntryProposal
	for rows.Next() {
		var p EntryProposal
		var aliases, locations string
		var created int64
		if err := rows.Scan(&p.ID, &p.MadeBy, &p.Title, &p.Type, &p.Year, &aliases, &locations, &p.Wikidata, &p.ImageURL, &p.URL, &p.LinkTitle,
			&p.Annotation, &p.SourceURL, &p.Excerpt, &p.SnapshotID, &p.Model, &p.PromptVersion, &p.Confidence,
			&p.Reason, &p.FoundBy, &created); err != nil {
			return nil, err
		}
		p.Aliases = splitAliases(aliases)
		if p.Locations, err = decodeLocations(locations); err != nil {
			return nil, err
		}
		p.Created = time.Unix(created, 0).UTC()
		proposals = append(proposals, p)
	}
	return proposals, rows.Err()
}

// ApproveEntryProposal creates the entry the curator settled on, with the
// proposal's Wikidata item, and publishes link on it when link has an
// address. The proposal's source and the link are recorded as reviewed. It returns the
// new entry's id.
// ProposalImages says where to look for images of an approved entry: its
// picture on Wikimedia Commons, and the page of its first link.
type ProposalImages struct {
	Commons bool
	Page    bool
}

func (s *Store) ApproveEntryProposal(ctx context.Context, id int64, entry EntryInput, link LinkInput, images ProposalImages) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	wikidata, sourceURL, err := pendingEntryProposal(ctx, tx, id)
	if err != nil {
		return 0, err
	}
	entry.Wikidata = wikidata
	entryID, err := s.createEntry(ctx, tx, entry, false)
	if err != nil {
		return 0, err
	}
	now := s.timestamp()
	if link.URL != "" {
		var snapshotID int64
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(snapshot_id, 0) FROM entry_proposals WHERE id = ?`, id).Scan(&snapshotID); err != nil {
			return 0, err
		}
		if _, err := s.addLink(ctx, tx, entryID, link, snapshotID); err != nil {
			return 0, err
		}
		if err := markReviewed(ctx, tx, link.URL, now); err != nil {
			return 0, err
		}
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE entry_proposals SET state = 'approved', entry_id = ?, reviewed = ? WHERE id = ?`, entryID, now, id); err != nil {
		return 0, err
	}
	// Links that waited for the work are for its entry now.
	if _, err := tx.ExecContext(ctx,
		`UPDATE proposals SET entry_id = ? WHERE entry_proposal_id = ? AND state = 'pending'`, entryID, id); err != nil {
		return 0, err
	}
	if sourceURL != "" {
		if err := markReviewed(ctx, tx, sourceURL, now); err != nil {
			return 0, err
		}
	}
	if images.Commons {
		var imageURL string
		if err := tx.QueryRowContext(ctx, `SELECT image_url FROM entry_proposals WHERE id = ?`, id).Scan(&imageURL); err != nil {
			return 0, err
		}
		if imageURL != "" {
			if _, err := queueImageImport(ctx, tx, entryID, imageURL, now); err != nil {
				return 0, err
			}
		}
	}
	if images.Page && link.URL != "" {
		if _, err := queueImageImport(ctx, tx, entryID, link.URL, now); err != nil {
			return 0, err
		}
	}
	return entryID, tx.Commit()
}

// RejectEntryProposal rejects a pending entry proposal. Its Wikidata item
// is not proposed again, and its source is recorded as reviewed.
func (s *Store) RejectEntryProposal(ctx context.Context, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	_, sourceURL, err := pendingEntryProposal(ctx, tx, id)
	if err != nil {
		return err
	}
	now := s.timestamp()
	if _, err := tx.ExecContext(ctx,
		`UPDATE entry_proposals SET state = 'rejected', reviewed = ? WHERE id = ?`, now, id); err != nil {
		return err
	}
	if sourceURL != "" {
		if err := markReviewed(ctx, tx, sourceURL, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func pendingEntryProposal(ctx context.Context, tx *sql.Tx, id int64) (wikidata, sourceURL string, err error) {
	var state string
	err = tx.QueryRowContext(ctx,
		`SELECT state, COALESCE(wikidata, ''), source_url FROM entry_proposals WHERE id = ?`, id).
		Scan(&state, &wikidata, &sourceURL)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNotFound
	}
	if err != nil {
		return "", "", err
	}
	if state != "pending" {
		return "", "", ErrNotPending
	}
	return wikidata, sourceURL, nil
}

// What a seed run asks for.
const (
	// SeedWorks looks for works the portal does not know yet.
	SeedWorks = "works"
	// SeedLocations looks up where the known works without a location are.
	SeedLocations = "locations"
	// SeedCommons looks for works, and pictures of the known ones without,
	// on Wikimedia Commons.
	SeedCommons = "commons"
)

// SeedRun is a request to seed the catalog, or to fill in its locations.
type SeedRun struct {
	ID       int64
	State    string // "queued", "working", "done" or "failed"
	Found    int    // works found in Wikidata, or those it has a location for
	Proposed int    // of those, the ones with something new to propose
	Pictured int    // entries it looks for pictures of
	Error    string
	Updated  time.Time
}

// QueueSeed asks for a run of a kind, such as SeedWorks. It fails
// with ErrAlreadyKnown while one of that kind is queued or under way.
func (s *Store) QueueSeed(ctx context.Context, kind string) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var busy bool
	if err := tx.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM seed_runs WHERE kind = ? AND state IN ('queued', 'working'))`, kind).Scan(&busy); err != nil {
		return 0, err
	}
	if busy {
		return 0, ErrAlreadyKnown
	}
	now := s.timestamp()
	res, err := tx.ExecContext(ctx, `INSERT INTO seed_runs (kind, state, created, updated) VALUES (?, 'queued', ?, ?)`, kind, now, now)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// ClaimSeedRun marks the oldest queued run as under way and returns its
// id and kind. It returns false when none is queued.
func (s *Store) ClaimSeedRun(ctx context.Context) (id int64, kind string, ok bool, err error) {
	err = s.db.QueryRowContext(ctx, `
		UPDATE seed_runs SET state = 'working', updated = ?
		WHERE id = (SELECT id FROM seed_runs WHERE state = 'queued' ORDER BY id LIMIT 1)
		RETURNING id, kind`, s.timestamp()).Scan(&id, &kind)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", false, nil
	}
	return id, kind, err == nil, err
}

// FinishSeedRun records how many works a run found, how many of those it
// proposed, and how many entries it looks for pictures of.
func (s *Store) FinishSeedRun(ctx context.Context, id int64, found, proposed, pictured int) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE seed_runs SET state = 'done', found = ?, proposed = ?, pictured = ?, updated = ? WHERE id = ?`,
		found, proposed, pictured, s.timestamp(), id)
	if err != nil {
		return err
	}
	return requireOneRow(res)
}

// FailSeedRun records why a run failed.
func (s *Store) FailSeedRun(ctx context.Context, id int64, reason string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE seed_runs SET state = 'failed', error = ?, updated = ? WHERE id = ?`, reason, s.timestamp(), id)
	if err != nil {
		return err
	}
	return requireOneRow(res)
}

// LatestSeedRun returns the most recent run of a kind; false when there was none.
func (s *Store) LatestSeedRun(ctx context.Context, kind string) (SeedRun, bool, error) {
	var run SeedRun
	var updated int64
	err := s.db.QueryRowContext(ctx,
		`SELECT id, state, found, proposed, pictured, error, updated FROM seed_runs WHERE kind = ? ORDER BY id DESC LIMIT 1`, kind).
		Scan(&run.ID, &run.State, &run.Found, &run.Proposed, &run.Pictured, &run.Error, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return SeedRun{}, false, nil
	}
	if err != nil {
		return SeedRun{}, false, err
	}
	run.Updated = time.Unix(updated, 0).UTC()
	return run, true, nil
}

// Known is how many of the works a run found were entries or proposed
// before.
func (r SeedRun) Known() int { return r.Found - r.Proposed }
