package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// ErrAnnotationChanged is returned when a redraft is approved for an
// annotation that changed since it was redrafted.
var ErrAnnotationChanged = errors.New("the annotation changed since it was redrafted")

// AnnotationDraft is a model's redraft of a link's annotation, waiting for
// review.
type AnnotationDraft struct {
	ID         int64
	ResourceID int64
	EntryID    int64
	// State is "queued", "working", "ready" (for review), "failed",
	// "approved" or "rejected".
	State string
	// SnapshotID is the page it was redrafted from; BaseAnnotation the
	// annotation it was made against, and Annotation the redraft.
	SnapshotID     int64
	BaseAnnotation string
	Annotation     string
	Model          string
	PromptVersion  string
	Error          string
	Created        time.Time
	Updated        time.Time
}

// Busy tells whether the redraft waits or is under way.
func (d AnnotationDraft) Busy() bool { return d.State == "queued" || d.State == "working" }

// AnnotationDraftDone is what redrafting an annotation made: the
// annotation, and the page it was made from.
type AnnotationDraftDone struct {
	Page           PageRead
	BaseAnnotation string
	Annotation     string
	Model          string
	PromptVersion  string
}

const annotationDraftColumns = `d.id, d.resource_id, r.entry_id, d.state, COALESCE(d.snapshot_id, 0), d.base_annotation,
	d.annotation, d.model, d.prompt_version, d.error, d.created, d.updated`

const annotationDraftFrom = ` FROM annotation_drafts d JOIN resources r ON r.id = d.resource_id`

func scanAnnotationDraft(row interface{ Scan(...any) error }) (AnnotationDraft, error) {
	var d AnnotationDraft
	var created, updated int64
	err := row.Scan(&d.ID, &d.ResourceID, &d.EntryID, &d.State, &d.SnapshotID, &d.BaseAnnotation, &d.Annotation,
		&d.Model, &d.PromptVersion, &d.Error, &created, &updated)
	d.Created = time.Unix(created, 0).UTC()
	d.Updated = time.Unix(updated, 0).UTC()
	return d, err
}

// QueueAnnotationDraft asks for a redraft of a link's annotation. It fails
// with ErrAlreadyKnown while one waits or is under way, and with
// ErrNotFound when there is no such link or its entry is discarded.
func (s *Store) QueueAnnotationDraft(ctx context.Context, resourceID int64) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var live, busy bool
	if err := tx.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM resources r JOIN entries e ON e.id = r.entry_id
		               WHERE r.id = ? AND e.discarded IS NULL),
		       EXISTS (SELECT 1 FROM annotation_drafts WHERE resource_id = ? AND state IN ('queued', 'working'))`,
		resourceID, resourceID).Scan(&live, &busy); err != nil {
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
		`INSERT INTO annotation_drafts (resource_id, state, created, updated) VALUES (?, 'queued', ?, ?)`,
		resourceID, now, now)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// ClaimAnnotationDraft marks the oldest queued redraft as under way. It
// returns false when none is queued.
func (s *Store) ClaimAnnotationDraft(ctx context.Context) (AnnotationDraft, bool, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `
		UPDATE annotation_drafts SET state = 'working', updated = ?
		WHERE id = (SELECT id FROM annotation_drafts WHERE state = 'queued' ORDER BY id LIMIT 1)
		RETURNING id`, s.timestamp()).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return AnnotationDraft{}, false, nil
	}
	if err != nil {
		return AnnotationDraft{}, false, err
	}
	d, err := s.AnnotationDraftByID(ctx, id)
	return d, err == nil, err
}

// FinishAnnotationDraft keeps a redraft for review, with the page it was
// made from. An earlier redraft of the link still waiting for review is
// set aside: the newer one replaces it.
func (s *Store) FinishAnnotationDraft(ctx context.Context, id int64, done AnnotationDraftDone) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var entryID int64
	if err := tx.QueryRowContext(ctx, `SELECT r.entry_id`+annotationDraftFrom+` WHERE d.id = ?`, id).Scan(&entryID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	snapshotID, err := keepRead(ctx, tx, entryID, done.Page)
	if err != nil {
		return err
	}
	now := s.timestamp()
	if _, err := tx.ExecContext(ctx, `
		UPDATE annotation_drafts SET state = 'rejected', updated = ?
		WHERE state = 'ready' AND resource_id = (SELECT resource_id FROM annotation_drafts WHERE id = ?)`, now, id); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `
		UPDATE annotation_drafts SET state = 'ready', snapshot_id = ?, base_annotation = ?, annotation = ?, model = ?,
			prompt_version = ?, error = '', updated = ?
		WHERE id = ? AND state = 'working'`,
		snapshotID, done.BaseAnnotation, done.Annotation, done.Model, done.PromptVersion, now, id)
	if err != nil {
		return err
	}
	if err := requireOneRow(res); err != nil {
		return err
	}
	return tx.Commit()
}

// FailAnnotationDraft records why redrafting an annotation failed.
func (s *Store) FailAnnotationDraft(ctx context.Context, id int64, reason string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE annotation_drafts SET state = 'failed', error = ?, updated = ? WHERE id = ?`, reason, s.timestamp(), id)
	if err != nil {
		return err
	}
	return requireOneRow(res)
}

// OpenAnnotationDrafts returns, by link, the latest redraft of each of an
// entry's links unless it was reviewed: one waiting, under way, failed or
// ready for review.
func (s *Store) OpenAnnotationDrafts(ctx context.Context, entryID int64) (map[int64]*AnnotationDraft, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+annotationDraftColumns+annotationDraftFrom+`
		WHERE r.entry_id = ? AND d.state NOT IN ('approved', 'rejected')
		  AND d.id = (SELECT MAX(id) FROM annotation_drafts WHERE resource_id = d.resource_id)`, entryID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	open := map[int64]*AnnotationDraft{}
	for rows.Next() {
		d, err := scanAnnotationDraft(rows)
		if err != nil {
			return nil, err
		}
		open[d.ResourceID] = &d
	}
	return open, rows.Err()
}

// AnnotationDraftByID returns one redraft.
func (s *Store) AnnotationDraftByID(ctx context.Context, id int64) (AnnotationDraft, error) {
	d, err := scanAnnotationDraft(s.db.QueryRowContext(ctx,
		`SELECT `+annotationDraftColumns+annotationDraftFrom+` WHERE d.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return AnnotationDraft{}, ErrNotFound
	}
	return d, err
}

// ApproveAnnotationDraft makes a redraft its link's annotation, drafted
// from the page the redraft was made from. It fails with
// ErrAnnotationChanged when the annotation is no longer the one the
// redraft was made against, and with ErrNotPending when the redraft is not
// ready for review.
func (s *Store) ApproveAnnotationDraft(ctx context.Context, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	d, err := scanAnnotationDraft(tx.QueryRowContext(ctx,
		`SELECT `+annotationDraftColumns+annotationDraftFrom+` WHERE d.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if d.State != "ready" {
		return ErrNotPending
	}
	var annotation string
	if err := tx.QueryRowContext(ctx, `SELECT annotation FROM resources WHERE id = ?`, d.ResourceID).Scan(&annotation); err != nil {
		return err
	}
	if annotation != d.BaseAnnotation {
		return ErrAnnotationChanged
	}
	now := s.timestamp()
	if _, err := tx.ExecContext(ctx,
		`UPDATE resources SET annotation = ?, annotation_snapshot_id = ?, updated = ? WHERE id = ?`,
		d.Annotation, nullableID(d.SnapshotID), now, d.ResourceID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE annotation_drafts SET state = 'approved', updated = ? WHERE id = ?`, now, id); err != nil {
		return err
	}
	return tx.Commit()
}

// RejectAnnotationDraft sets a redraft aside.
func (s *Store) RejectAnnotationDraft(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE annotation_drafts SET state = 'rejected', updated = ? WHERE id = ? AND state IN ('ready', 'failed')`,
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

// WaitingDrafts is an entry with drafts ready for a curator's review.
type WaitingDrafts struct {
	EntryID     int64
	Title       string
	Post        bool
	Annotations int
}

// DraftsToReview returns the catalog's entries with a post draft or
// annotation redrafts ready for review, by title.
func (s *Store) DraftsToReview(ctx context.Context) ([]WaitingDrafts, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT e.id, e.title,
		       EXISTS (SELECT 1 FROM post_drafts pd WHERE pd.entry_id = e.id AND pd.state = 'ready'),
		       (SELECT COUNT(*) FROM annotation_drafts d JOIN resources r ON r.id = d.resource_id
		        WHERE r.entry_id = e.id AND d.state = 'ready')
		FROM entries e
		WHERE e.discarded IS NULL AND (
		      EXISTS (SELECT 1 FROM post_drafts pd WHERE pd.entry_id = e.id AND pd.state = 'ready')
		   OR EXISTS (SELECT 1 FROM annotation_drafts d JOIN resources r ON r.id = d.resource_id
		              WHERE r.entry_id = e.id AND d.state = 'ready'))
		ORDER BY e.title COLLATE NOCASE, e.id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var waiting []WaitingDrafts
	for rows.Next() {
		var w WaitingDrafts
		if err := rows.Scan(&w.EntryID, &w.Title, &w.Post, &w.Annotations); err != nil {
			return nil, err
		}
		waiting = append(waiting, w)
	}
	return waiting, rows.Err()
}
