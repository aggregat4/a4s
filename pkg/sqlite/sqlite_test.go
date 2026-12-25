package sqlite

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func openTest(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := Open(path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func query[T any](t *testing.T, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, statement string) T {
	t.Helper()
	var value T
	require.NoError(t, db.QueryRowContext(t.Context(), statement).Scan(&value))
	return value
}

func TestOpenAppliesTheSettings(t *testing.T) {
	db := openTest(t, filepath.Join(t.TempDir(), "test.db"))
	assert.Equal(t, 1, query[int](t, db, "PRAGMA foreign_keys"))
	assert.Equal(t, "wal", query[string](t, db, "PRAGMA journal_mode"))
	assert.Equal(t, 1, query[int](t, db, "PRAGMA synchronous"), "NORMAL")
	assert.Equal(t, 5000, query[int](t, db, "PRAGMA busy_timeout"))
	assert.Equal(t, 1, db.Stats().MaxOpenConnections)
}

func TestAnInMemoryDatabaseKeepsItsData(t *testing.T) {
	db := openTest(t, ":memory:")
	_, err := db.Exec("CREATE TABLE a (x); INSERT INTO a VALUES (1)")
	require.NoError(t, err)
	assert.Equal(t, 1, query[int](t, db, "SELECT count(*) FROM a"))
	assert.NoFileExists(t, ":memory:")
}

// SQLite compares dates as text, and its date functions know few formats.
func TestTimesAreStoredSoThatSQLiteUnderstandsThem(t *testing.T) {
	db := openTest(t, ":memory:")
	_, err := db.Exec("CREATE TABLE a (id INTEGER PRIMARY KEY, at DATETIME)")
	require.NoError(t, err)

	first := time.Date(2026, 12, 25, 9, 0, 0, 500_000_000, time.FixedZone("CET", 3600))
	second := time.Date(2026, 12, 25, 8, 30, 0, 0, time.UTC)
	for _, at := range []time.Time{first, second} {
		_, err := db.Exec("INSERT INTO a (at) VALUES (?)", at)
		require.NoError(t, err)
	}

	assert.Equal(t, "2026-12-25 08:00:00.5+00:00", query[string](t, db, "SELECT CAST(at AS TEXT) FROM a WHERE id = 1"))
	assert.Equal(t, "2026-12-25 08:00:00", query[string](t, db, "SELECT datetime(at) FROM a WHERE id = 1"))
	assert.Equal(t, 1, query[int](t, db, "SELECT id FROM a ORDER BY at LIMIT 1"), "sorted by time, not by time zone")
	assert.True(t, first.Equal(query[time.Time](t, db, "SELECT at FROM a WHERE id = 1")))
}

// The older applications wrote their databases with github.com/mattn/go-sqlite3,
// and CURRENT_TIMESTAMP has a format of its own.
func TestTimesWrittenByOthersAreRead(t *testing.T) {
	db := openTest(t, ":memory:")
	_, err := db.Exec("CREATE TABLE a (at DATETIME)")
	require.NoError(t, err)
	want := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)
	for _, text := range []string{"2026-12-25 08:00:00+00:00", "2026-12-25 09:00:00+01:00", "2026-12-25 08:00:00"} {
		_, err := db.Exec("DELETE FROM a; INSERT INTO a VALUES (?)", text)
		require.NoError(t, err)
		assert.True(t, want.Equal(query[time.Time](t, db, "SELECT at FROM a")), text)
	}
}

func TestAPathMayContainAnyCharacter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "what? 100%25 #1&mode=ro.db")
	_, err := openTest(t, path).Exec("CREATE TABLE a (x)")
	require.NoError(t, err)
	assert.FileExists(t, path)
}

func TestOpenReportsAnUnusablePath(t *testing.T) {
	_, err := Open(filepath.Join(t.TempDir(), "missing", "test.db"))
	assert.Error(t, err)
}

func TestReadOnlyNeverWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	_, err := OpenReadOnly(path)
	require.Error(t, err)
	require.NoFileExists(t, path, "a wrong path must not create a database")

	_, err = openTest(t, path).Exec("CREATE TABLE a (x); INSERT INTO a VALUES (1)")
	require.NoError(t, err)
	db, err := OpenReadOnly(path)
	require.NoError(t, err)
	defer db.Close()
	db.SetMaxOpenConns(3)
	// The settings hold for each connection of the pool, not only the first.
	for range 3 {
		conn, err := db.Conn(t.Context())
		require.NoError(t, err)
		defer conn.Close()
		assert.Equal(t, 1, query[int](t, conn, "SELECT count(*) FROM a"))
		assert.Equal(t, 5000, query[int](t, conn, "PRAGMA busy_timeout"))
		_, err = conn.ExecContext(t.Context(), "INSERT INTO a VALUES (2)")
		assert.ErrorContains(t, err, "readonly")
	}
}

func TestReadOnlyLeavesABackupAsItIs(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "backup.db")
	_, err := openTest(t, ":memory:").Exec("CREATE TABLE a (x); VACUUM INTO ?", path)
	require.NoError(t, err)
	before, err := os.ReadFile(path)
	require.NoError(t, err)

	db, err := OpenReadOnly(path)
	require.NoError(t, err)
	assert.Equal(t, 0, query[int](t, db, "SELECT count(*) FROM a"))
	require.NoError(t, db.Close())

	after, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, before, after)
	files, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, files, 1)
}
