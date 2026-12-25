// Package sqlite opens SQLite databases with the settings that every
// application uses. It is the only package that knows the driver.
package sqlite

import (
	"database/sql"
	"fmt"
	"strings"

	_ "modernc.org/sqlite"
)

// The driver applies these to each connection it opens.
const (
	// By default the driver stores a time.Time in a format that neither SQLite's
	// date functions nor other drivers can read. In UTC, times sort as text.
	common = "?_busy_timeout=5000&_foreign_keys=on&_time_format=sqlite&_timezone=UTC"

	// With synchronous=FULL a change is on disk when its transaction ends, so a
	// power failure undoes nothing that a client was told is saved or revoked.
	readWrite = common + "&_journal_mode=WAL&_synchronous=FULL"
	readOnly  = common + "&mode=ro"
)

// Open opens the database at path, and creates it if it does not exist.
// ":memory:" gives a database for tests.
//
// The database has one connection: SQLite has one writer, and an in-memory
// database exists once per connection. So a query blocks forever while the
// same goroutine still reads the rows of another one or has a transaction open.
func Open(path string) (*sql.DB, error) {
	return open(path, readWrite)
}

// OpenReadOnly opens an existing database only for reading. It has one
// connection too, but a caller may allow more: readers do not block each other.
func OpenReadOnly(path string) (*sql.DB, error) {
	return open(path, readOnly)
}

// In a URI these characters would end the path or start an escape sequence.
var escapePath = strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23")

func open(path, settings string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", "file:"+escapePath.Replace(path)+settings)
	if err != nil {
		return nil, fmt.Errorf("open database %s: %w", path, err)
	}
	db.SetMaxOpenConns(1)
	// sql.Open does not connect yet.
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("open database %s: %w", path, err)
	}
	return db, nil
}
