package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// ErrOverBudget is returned when a paid call would go over the monthly
// budget.
var ErrOverBudget = errors.New("the next paid call would go over this month's budget")

// Amounts of money are millionths of the budget's currency.

// What paid calls are recorded as. Calls the portal makes on its own,
// searching and drafting what it found, are monitoring, which has a
// limit of its own within the monthly budget.
const (
	PurposeDraft       = "draft"
	PurposeSearch      = "search"
	PurposeFoundDraft  = "found-draft"
	PurposeResearch    = "research"
	PurposePost        = "post"
	PurposeAnnotation  = "annotation"
	PurposeDescription = "description"
)

// MonitoringPurposes are the purposes the monitoring limit covers.
var MonitoringPurposes = []string{PurposeSearch, PurposeFoundDraft}

// CurationPurposes are the purposes the curation limit covers: work a
// curator asks for on an entry.
var CurationPurposes = []string{PurposeResearch, PurposePost, PurposeAnnotation, PurposeDescription}

// Limit bounds what this month's calls of some purposes may cost; no
// purposes means all of them.
type Limit struct {
	Purposes []string
	Amount   int64
}

// Reserve sets aside the most a paid call can cost, before it is made. It
// fails with ErrOverBudget when what this month's calls cost or have set
// aside, with this one, would exceed any of the limits.
func (s *Store) Reserve(ctx context.Context, purpose string, amount int64, limits []Limit, detail string) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	month := s.month()
	for _, limit := range limits {
		spent, err := monthSpent(ctx, tx, month, limit.Purposes...)
		if err != nil {
			return 0, err
		}
		if spent+amount > limit.Amount {
			return 0, ErrOverBudget
		}
	}
	res, err := tx.ExecContext(ctx, `
		INSERT INTO spending (at, month, purpose, state, reserved, detail) VALUES (?, ?, ?, 'reserved', ?, ?)`,
		s.timestamp(), month, purpose, amount, detail)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// Settle records what a reserved call cost.
func (s *Store) Settle(ctx context.Context, id, cost int64) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE spending SET state = 'settled', cost = ? WHERE id = ? AND state = 'reserved'`, cost, id)
	if err != nil {
		return err
	}
	return requireOneRow(res)
}

// SettleInterrupted counts the calls that were under way when the server
// stopped at what they reserved: whether they were charged is not known.
func (s *Store) SettleInterrupted(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `UPDATE spending SET state = 'settled', cost = reserved WHERE state = 'reserved'`)
	return err
}

// MonthSpent returns what this month's calls of the purposes cost, or of
// all calls without purposes, counting calls under way at what they
// reserved.
func (s *Store) MonthSpent(ctx context.Context, purposes ...string) (int64, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	return monthSpent(ctx, tx, s.month(), purposes...)
}

func monthSpent(ctx context.Context, tx *sql.Tx, month string, purposes ...string) (int64, error) {
	query := `SELECT COALESCE(SUM(COALESCE(cost, reserved)), 0) FROM spending WHERE month = ?`
	args := []any{month}
	if len(purposes) > 0 {
		query += ` AND purpose IN (?` + strings.Repeat(", ?", len(purposes)-1) + `)`
		for _, p := range purposes {
			args = append(args, p)
		}
	}
	var spent int64
	err := tx.QueryRowContext(ctx, query, args...).Scan(&spent)
	return spent, err
}

func (s *Store) month() string { return s.now().UTC().Format("2006-01") }
