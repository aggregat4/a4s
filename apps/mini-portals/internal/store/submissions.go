package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Submission is a URL waiting to be read and drafted into a proposal.
type Submission struct {
	ID      int64
	URL     string
	State   string // "queued", "working", "done" or "failed"
	Error   string
	Created time.Time
	// Updated is when its state last changed; only UnreadablePages sets
	// it.
	Updated time.Time
	// FoundBy says how the portal found the page; empty for a page a
	// curator submitted.
	FoundBy string
	RunID   int64
}

// Submit queues a URL. It fails with ErrAlreadyKnown when the URL was
// reviewed, waits for review, or is queued already.
func (s *Store) Submit(ctx context.Context, url string) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	known, err := isKnown(ctx, tx, url)
	if err != nil {
		return 0, err
	}
	if known {
		return 0, ErrAlreadyKnown
	}
	now := s.timestamp()
	res, err := tx.ExecContext(ctx,
		`INSERT INTO submissions (url, state, created, updated) VALUES (?, 'queued', ?, ?)`, url, now, now)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// isKnown tells whether a source was reviewed, waits for review in a
// proposal, or waits in a submission.
func isKnown(ctx context.Context, tx *sql.Tx, url string) (bool, error) {
	var known bool
	err := tx.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM sources WHERE url = ?)
		    OR EXISTS (SELECT 1 FROM resources WHERE url = ?)
		    OR EXISTS (SELECT 1 FROM proposals WHERE source_url = ? AND state = 'pending')
		    OR EXISTS (SELECT 1 FROM entry_proposals WHERE source_url = ? AND state = 'pending')
		    OR EXISTS (SELECT 1 FROM submissions WHERE url = ? AND state IN ('queued', 'working', 'failed'))`,
		url, url, url, url, url).Scan(&known)
	return known, err
}

// ClaimSubmission marks the oldest queued submission as being worked on
// and returns it. It returns false when none is queued.
func (s *Store) ClaimSubmission(ctx context.Context) (Submission, bool, error) {
	var sub Submission
	var created int64
	err := s.db.QueryRowContext(ctx, `
		UPDATE submissions SET state = 'working', updated = ?
		WHERE id = (SELECT id FROM submissions WHERE state = 'queued' ORDER BY created, id LIMIT 1)
		RETURNING id, url, state, error, created, found_by, COALESCE(run_id, 0)`, s.timestamp()).
		Scan(&sub.ID, &sub.URL, &sub.State, &sub.Error, &created, &sub.FoundBy, &sub.RunID)
	if errors.Is(err, sql.ErrNoRows) {
		return Submission{}, false, nil
	}
	if err != nil {
		return Submission{}, false, err
	}
	sub.Created = time.Unix(created, 0).UTC()
	return sub, true, nil
}

// CompleteSubmission turns a submission into a pending proposal, in one
// transaction with the snapshot it was drafted from.
func (s *Store) CompleteSubmission(ctx context.Context, id int64, snapshot Snapshot, in ProposalInput) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	now := s.timestamp()
	if in.SnapshotID, err = insertSnapshot(ctx, tx, snapshot); err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, `
		INSERT INTO proposals (kind, state, entry_id, url, title, annotation, source_url, excerpt, made_by,
			snapshot_id, model, prompt_version, confidence, reason, found_by, entry_proposal_id, created)
		VALUES ('add_link', 'pending', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		nullableID(in.EntryID), in.URL, in.Title, in.Annotation, in.SourceURL, in.Excerpt, in.MadeBy,
		in.SnapshotID, in.Model, in.PromptVersion, in.Confidence, in.Reason, in.FoundBy, nullableID(in.EntryProposalID), now)
	if err != nil {
		return 0, err
	}
	proposalID, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if err := finishSubmission(ctx, tx, id, proposalID, now); err != nil {
		return 0, err
	}
	return proposalID, tx.Commit()
}

// CompleteSubmissionAsEntry turns a submission that no entry fits into a
// pending proposal for a new entry, with the submission as its first link.
func (s *Store) CompleteSubmissionAsEntry(ctx context.Context, id int64, snapshot Snapshot, in EntryProposalInput) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	now := s.timestamp()
	if in.SnapshotID, err = insertSnapshot(ctx, tx, snapshot); err != nil {
		return 0, err
	}
	proposalID, err := insertEntryProposal(ctx, tx, in, now)
	if err != nil {
		return 0, err
	}
	// proposal_id refers to link proposals; an entry proposal is found by
	// its source.
	if err := finishSubmission(ctx, tx, id, 0, now); err != nil {
		return 0, err
	}
	return proposalID, tx.Commit()
}

func insertSnapshot(ctx context.Context, tx *sql.Tx, snapshot Snapshot) (int64, error) {
	res, err := tx.ExecContext(ctx, `
		INSERT INTO snapshots (url, final_url, fetched, content_type, title, text, sha256)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		snapshot.URL, snapshot.FinalURL, snapshot.Fetched.UTC().Unix(), snapshot.ContentType, snapshot.Title, snapshot.Text, snapshot.SHA256)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func finishSubmission(ctx context.Context, tx *sql.Tx, id, proposalID int64, now int64) error {
	res, err := tx.ExecContext(ctx,
		`UPDATE submissions SET state = 'done', proposal_id = ?, updated = ? WHERE id = ? AND state = 'working'`,
		nullableID(proposalID), now, id)
	if err != nil {
		return err
	}
	return requireOneRow(res)
}

// FailSubmission records why a submission could not be drafted.
func (s *Store) FailSubmission(ctx context.Context, id int64, reason string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE submissions SET state = 'failed', error = ?, updated = ? WHERE id = ?`, reason, s.timestamp(), id)
	if err != nil {
		return err
	}
	return requireOneRow(res)
}

// RetrySubmission queues a failed submission again.
func (s *Store) RetrySubmission(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE submissions SET state = 'queued', error = '', updated = ? WHERE id = ? AND state = 'failed'`, s.timestamp(), id)
	if err != nil {
		return err
	}
	return requireOneRow(res)
}

// DismissSubmission removes a failed submission. A page the portal found
// is remembered, so that searches leave it out from then on.
func (s *Store) DismissSubmission(ctx context.Context, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var url, foundBy string
	err = tx.QueryRowContext(ctx, `DELETE FROM submissions WHERE id = ? AND state = 'failed' RETURNING url, found_by`, id).
		Scan(&url, &foundBy)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if foundBy != "" {
		if err := skipPage(ctx, tx, url, s.timestamp()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// OpenSubmissions returns the submissions not yet turned into proposals,
// oldest first.
func (s *Store) OpenSubmissions(ctx context.Context) ([]Submission, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, url, state, error, created, found_by FROM submissions
		WHERE state IN ('queued', 'working', 'failed') ORDER BY created, id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var subs []Submission
	for rows.Next() {
		var sub Submission
		var created int64
		if err := rows.Scan(&sub.ID, &sub.URL, &sub.State, &sub.Error, &created, &sub.FoundBy); err != nil {
			return nil, err
		}
		sub.Created = time.Unix(created, 0).UTC()
		subs = append(subs, sub)
	}
	return subs, rows.Err()
}

// RequeueInterrupted queues again the submissions, seed runs, image
// imports, search runs, research and drafts that were being worked on
// when the server stopped.
func (s *Store) RequeueInterrupted(ctx context.Context) error {
	now := s.timestamp()
	if _, err := s.db.ExecContext(ctx,
		`UPDATE submissions SET state = 'queued', updated = ? WHERE state = 'working'`, now); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE seed_runs SET state = 'queued', updated = ? WHERE state = 'working'`, now); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE image_imports SET state = 'queued', updated = ? WHERE state = 'working'`, now); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE research SET state = 'queued', updated = ? WHERE state = 'working'`, now); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE post_drafts SET state = 'queued', updated = ? WHERE state = 'working'`, now); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE annotation_drafts SET state = 'queued', updated = ? WHERE state = 'working'`, now); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `UPDATE search_runs SET state = 'queued', updated = ? WHERE state = 'working'`, now)
	return err
}

// Snapshot is a page as it was read.
type Snapshot struct {
	URL         string
	FinalURL    string
	Fetched     time.Time
	ContentType string
	Title       string
	Text        string
	SHA256      string
}
