package store

import (
	"context"
	"database/sql"
	"errors"
)

// ErrOverBudget is returned when a paid call would go over the monthly
// budget.
var ErrOverBudget = errors.New("the next paid call would go over this month's budget")

// Amounts of money are millionths of the budget's currency.

// Reserve sets aside the most a paid call can cost, before it is made. It
// fails with ErrOverBudget when what this month's calls cost or have set
// aside, with this one, would exceed limit.
func (s *Store) Reserve(ctx context.Context, purpose string, amount, limit int64, detail string) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	month := s.month()
	spent, err := monthSpent(ctx, tx, month)
	if err != nil {
		return 0, err
	}
	if spent+amount > limit {
		return 0, ErrOverBudget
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

// MonthSpent returns what this month's calls cost, counting calls under way
// at what they reserved.
func (s *Store) MonthSpent(ctx context.Context) (int64, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	return monthSpent(ctx, tx, s.month())
}

func monthSpent(ctx context.Context, tx *sql.Tx, month string) (int64, error) {
	var spent int64
	err := tx.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(COALESCE(cost, reserved)), 0) FROM spending WHERE month = ?`, month).Scan(&spent)
	return spent, err
}

func (s *Store) month() string { return s.now().UTC().Format("2006-01") }
