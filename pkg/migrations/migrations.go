// Package migrations brings the schema of a SQLite database up to date.
package migrations

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
)

// Migration is one step of a schema. It runs in a transaction, where SQLite
// ignores or refuses PRAGMAs such as foreign_keys and journal_mode: set those
// for every connection when opening the database.
type Migration struct {
	SequenceId int
	Sql        string
}

// MigrateSchema applies the migrations that the database doesn't have yet, in
// the given order. Each is applied completely or not at all, so after a failure
// it can be corrected and run again.
//
// Foreign keys are not enforced meanwhile. Otherwise a migration that rebuilds a
// table, by copying it and dropping the original, would delete the rows that
// refer to it. A migration that leaves broken references behind fails instead.
func MigrateSchema(db *sql.DB, migrations []Migration) (err error) {
	ctx := context.Background()
	// PRAGMA foreign_keys belongs to a connection, so everything uses this one.
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS migrations (sequence_id INTEGER NOT NULL PRIMARY KEY)"); err != nil {
		return err
	}

	var enforced bool
	if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&enforced); err != nil {
		return err
	}
	if enforced {
		if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys = OFF"); err != nil {
			return err
		}
		defer func() {
			_, restoreErr := conn.ExecContext(ctx, "PRAGMA foreign_keys = ON")
			err = errors.Join(err, restoreErr)
		}()
	}

	for _, migration := range migrations {
		if err := apply(ctx, conn, migration); err != nil {
			return fmt.Errorf("migration %d: %w", migration.SequenceId, err)
		}
	}
	return nil
}

func apply(ctx context.Context, conn *sql.Conn, migration Migration) error {
	var applied bool
	err := conn.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM migrations WHERE sequence_id = ?)", migration.SequenceId).Scan(&applied)
	if err != nil || applied {
		return err
	}
	log.Printf("Executing migration %d", migration.SequenceId)

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Databases can hold broken references from before foreign keys were
	// enforced. Those are not this migration's fault.
	before, err := brokenReferences(ctx, tx)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, migration.Sql); err != nil {
		return err
	}
	after, err := brokenReferences(ctx, tx)
	if err != nil {
		return err
	}
	if after > before {
		return fmt.Errorf("it breaks %d foreign key references", after-before)
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO migrations (sequence_id) VALUES (?)", migration.SequenceId); err != nil {
		return err
	}
	return tx.Commit()
}

func brokenReferences(ctx context.Context, tx *sql.Tx) (int, error) {
	var count int
	err := tx.QueryRowContext(ctx, "SELECT count(*) FROM pragma_foreign_key_check").Scan(&count)
	return count, err
}
