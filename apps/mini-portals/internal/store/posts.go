package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// ErrPostChanged is returned when a draft is approved for a post that
// changed since it was drafted.
var ErrPostChanged = errors.New("the post changed since it was drafted")

// PostDraft is a model's draft of an entry's post, waiting for review.
type PostDraft struct {
	ID      int64
	EntryID int64
	// State is "queued", "working", "ready" (for review), "failed",
	// "approved" or "rejected".
	State       string
	Instruction string
	ResearchID  int64 // the précis it drew on; 0 if none
	// BasePost is the post the draft was made against, and Post the draft.
	BasePost      string
	Post          string
	Model         string
	PromptVersion string
	Error         string
	Created       time.Time
	Updated       time.Time
}

// Busy tells whether the draft waits or is under way.
func (d PostDraft) Busy() bool { return d.State == "queued" || d.State == "working" }

// PostDraftDone is what drafting a post made, and the pages it was made
// from.
type PostDraftDone struct {
	Pages         []PageRead
	BasePost      string
	Post          string
	ResearchID    int64
	Model         string
	PromptVersion string
}

const postDraftColumns = `id, entry_id, state, instruction, COALESCE(research_id, 0), base_post, post, model,
	prompt_version, error, created, updated`

func scanPostDraft(row interface{ Scan(...any) error }) (PostDraft, error) {
	var d PostDraft
	var created, updated int64
	err := row.Scan(&d.ID, &d.EntryID, &d.State, &d.Instruction, &d.ResearchID, &d.BasePost, &d.Post, &d.Model,
		&d.PromptVersion, &d.Error, &created, &updated)
	d.Created = time.Unix(created, 0).UTC()
	d.Updated = time.Unix(updated, 0).UTC()
	return d, err
}

// QueuePostDraft asks for a draft of an entry's post. It fails with
// ErrAlreadyKnown while a draft for it waits or is under way, and with
// ErrNotFound when there is no such entry or it is discarded.
func (s *Store) QueuePostDraft(ctx context.Context, entryID int64, instruction string) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var live, busy bool
	if err := tx.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM entries WHERE id = ? AND discarded IS NULL),
		       EXISTS (SELECT 1 FROM post_drafts WHERE entry_id = ? AND state IN ('queued', 'working'))`,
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
		`INSERT INTO post_drafts (entry_id, state, instruction, created, updated) VALUES (?, 'queued', ?, ?, ?)`,
		entryID, instruction, now, now)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// ClaimPostDraft marks the oldest queued draft as under way. It returns
// false when none is queued.
func (s *Store) ClaimPostDraft(ctx context.Context) (PostDraft, bool, error) {
	d, err := scanPostDraft(s.db.QueryRowContext(ctx, `
		UPDATE post_drafts SET state = 'working', updated = ?
		WHERE id = (SELECT id FROM post_drafts WHERE state = 'queued' ORDER BY id LIMIT 1)
		RETURNING `+postDraftColumns, s.timestamp()))
	if errors.Is(err, sql.ErrNoRows) {
		return PostDraft{}, false, nil
	}
	return d, err == nil, err
}

// FinishPostDraft keeps a draft for review. An earlier draft of the entry
// still waiting for review is set aside: the newer one replaces it.
func (s *Store) FinishPostDraft(ctx context.Context, id int64, done PostDraftDone) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	now := s.timestamp()
	if _, err := tx.ExecContext(ctx, `
		UPDATE post_drafts SET state = 'rejected', updated = ?
		WHERE state = 'ready' AND entry_id = (SELECT entry_id FROM post_drafts WHERE id = ?)`, now, id); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `
		UPDATE post_drafts SET state = 'ready', base_post = ?, post = ?, research_id = ?, model = ?,
			prompt_version = ?, error = '', updated = ?
		WHERE id = ? AND state = 'working'`,
		done.BasePost, done.Post, nullableID(done.ResearchID), done.Model, done.PromptVersion, now, id)
	if err != nil {
		return err
	}
	if err := requireOneRow(res); err != nil {
		return err
	}
	var entryID int64
	if err := tx.QueryRowContext(ctx, `SELECT entry_id FROM post_drafts WHERE id = ?`, id).Scan(&entryID); err != nil {
		return err
	}
	for _, page := range done.Pages {
		snapshotID, err := keepRead(ctx, tx, entryID, page)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO post_draft_sources (post_draft_id, snapshot_id) VALUES (?, ?)`, id, snapshotID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// FailPostDraft records why drafting a post failed.
func (s *Store) FailPostDraft(ctx context.Context, id int64, reason string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE post_drafts SET state = 'failed', error = ?, updated = ? WHERE id = ?`, reason, s.timestamp(), id)
	if err != nil {
		return err
	}
	return requireOneRow(res)
}

// OpenPostDraft returns an entry's latest draft unless it was reviewed:
// one waiting, under way, failed or ready for review. It returns false
// when there is none.
func (s *Store) OpenPostDraft(ctx context.Context, entryID int64) (PostDraft, bool, error) {
	d, err := scanPostDraft(s.db.QueryRowContext(ctx, `SELECT `+postDraftColumns+` FROM post_drafts
		WHERE entry_id = ? AND id = (SELECT MAX(id) FROM post_drafts WHERE entry_id = ?)
		AND state NOT IN ('approved', 'rejected')`, entryID, entryID))
	if errors.Is(err, sql.ErrNoRows) {
		return PostDraft{}, false, nil
	}
	return d, err == nil, err
}

// OpenPostDrafts returns, by entry, what OpenPostDraft does for each entry
// that has one.
func (s *Store) OpenPostDrafts(ctx context.Context) (map[int64]*PostDraft, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+postDraftColumns+` FROM post_drafts
		WHERE id IN (SELECT MAX(id) FROM post_drafts GROUP BY entry_id)
		AND state NOT IN ('approved', 'rejected')`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	open := map[int64]*PostDraft{}
	for rows.Next() {
		d, err := scanPostDraft(rows)
		if err != nil {
			return nil, err
		}
		open[d.EntryID] = &d
	}
	return open, rows.Err()
}

// PostDraftByID returns one draft.
func (s *Store) PostDraftByID(ctx context.Context, id int64) (PostDraft, error) {
	d, err := scanPostDraft(s.db.QueryRowContext(ctx, `SELECT `+postDraftColumns+` FROM post_drafts WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return PostDraft{}, ErrNotFound
	}
	return d, err
}

// ApprovePostDraft makes a draft the entry's post. It fails with
// ErrPostChanged when the post is no longer the one the draft was made
// against, and with ErrNotPending when the draft is not ready for review.
func (s *Store) ApprovePostDraft(ctx context.Context, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	d, err := scanPostDraft(tx.QueryRowContext(ctx, `SELECT `+postDraftColumns+` FROM post_drafts WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if d.State != "ready" {
		return ErrNotPending
	}
	var post string
	if err := tx.QueryRowContext(ctx, `SELECT post FROM entries WHERE id = ?`, d.EntryID).Scan(&post); err != nil {
		return err
	}
	if post != d.BasePost {
		return ErrPostChanged
	}
	now := s.timestamp()
	if _, err := tx.ExecContext(ctx, `UPDATE entries SET post = ?, updated = ? WHERE id = ?`, d.Post, now, d.EntryID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE post_drafts SET state = 'approved', updated = ? WHERE id = ?`, now, id); err != nil {
		return err
	}
	// The post is drafted from these pages now: each link's is the page
	// read at its address, and links it was not drafted from have none.
	if _, err := tx.ExecContext(ctx, `
		UPDATE resources SET post_snapshot_id = (
			SELECT MAX(sn.id) FROM post_draft_sources ps JOIN snapshots sn ON sn.id = ps.snapshot_id
			WHERE ps.post_draft_id = ?1
			  AND (sn.url = resources.url OR sn.id IN (resources.read_snapshot_id, resources.annotation_snapshot_id)))
		WHERE entry_id = ?2`, id, d.EntryID); err != nil {
		return err
	}
	return tx.Commit()
}

// RejectPostDraft sets a draft aside.
func (s *Store) RejectPostDraft(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE post_drafts SET state = 'rejected', updated = ? WHERE id = ? AND state IN ('ready', 'failed')`,
		s.timestamp(), id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		if err != nil {
			return err
		}
		return ErrNotPending
	}
	return nil
}
