package migrations

import (
	"database/sql"
	"testing"

	"github.com/aggregat4/a4s/pkg/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func open(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sqlite.Open(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func count(t *testing.T, db *sql.DB, query string) int {
	t.Helper()
	var n int
	require.NoError(t, db.QueryRow(query).Scan(&n))
	return n
}

func TestMigrationsAreAppliedOnce(t *testing.T) {
	db := open(t)
	schema := []Migration{{1, "CREATE TABLE a (x)"}, {2, "INSERT INTO a VALUES (1)"}}
	require.NoError(t, MigrateSchema(db, schema[:1]))
	require.NoError(t, MigrateSchema(db, schema))
	require.NoError(t, MigrateSchema(db, schema))
	assert.Equal(t, 1, count(t, db, "SELECT count(*) FROM a"))
}

func TestFailedMigrationLeavesNothingBehind(t *testing.T) {
	db := open(t)
	first := Migration{1, "CREATE TABLE a (x)"}
	err := MigrateSchema(db, []Migration{first, {2, "CREATE TABLE b (x); INSERT INTO a VALUES (1); INSERT INTO missing VALUES (1);"}})
	require.ErrorContains(t, err, "missing")
	assert.Equal(t, 0, count(t, db, "SELECT count(*) FROM sqlite_master WHERE name = 'b'"))
	assert.Equal(t, 0, count(t, db, "SELECT count(*) FROM a"))

	// The next start with a corrected migration works.
	require.NoError(t, MigrateSchema(db, []Migration{first, {2, "CREATE TABLE b (x); INSERT INTO a VALUES (1);"}}))
	assert.Equal(t, 1, count(t, db, "SELECT count(*) FROM a"))
}

const parentAndChild = `
	CREATE TABLE parent (id INTEGER PRIMARY KEY, name TEXT UNIQUE);
	CREATE TABLE child (id INTEGER PRIMARY KEY, parent_id INTEGER NOT NULL REFERENCES parent(id) ON DELETE CASCADE);
	INSERT INTO parent VALUES (1, 'a');
	INSERT INTO child VALUES (1, 1);`

func TestRebuildingATableKeepsTheRowsThatReferToIt(t *testing.T) {
	db := open(t)
	require.NoError(t, MigrateSchema(db, []Migration{{1, parentAndChild}, {2, `
		CREATE TABLE parent_new (id INTEGER PRIMARY KEY, name TEXT);
		INSERT INTO parent_new SELECT id, name FROM parent;
		DROP TABLE parent;
		ALTER TABLE parent_new RENAME TO parent;`}}))
	assert.Equal(t, 1, count(t, db, "SELECT count(*) FROM child"))

	// Foreign keys are enforced again afterwards.
	_, err := db.Exec("INSERT INTO child VALUES (2, 99)")
	assert.Error(t, err)
	_, err = db.Exec("DELETE FROM parent")
	require.NoError(t, err)
	assert.Equal(t, 0, count(t, db, "SELECT count(*) FROM child"))
}

func TestMigrationMayNotBreakReferences(t *testing.T) {
	db := open(t)
	err := MigrateSchema(db, []Migration{{1, parentAndChild}, {2, "DELETE FROM parent"}})
	require.ErrorContains(t, err, "foreign key")
	assert.Equal(t, 1, count(t, db, "SELECT count(*) FROM parent"))
}
