package migrations

import (
	"database/sql"
	"path/filepath"
	"testing"

	_ "github.com/mattn/go-sqlite3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

// forEachDriver runs a test with both SQLite drivers that the applications use,
// on a database that enforces foreign keys.
func forEachDriver(t *testing.T, test func(t *testing.T, db *sql.DB)) {
	for driver, parameters := range map[string]string{
		"sqlite":  "?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)",
		"sqlite3": "?_foreign_keys=on&_journal_mode=WAL",
	} {
		t.Run(driver, func(t *testing.T) {
			db, err := sql.Open(driver, "file:"+filepath.Join(t.TempDir(), "test.db")+parameters)
			require.NoError(t, err)
			defer db.Close()
			test(t, db)
		})
	}
}

func count(t *testing.T, db *sql.DB, query string) int {
	t.Helper()
	var n int
	require.NoError(t, db.QueryRow(query).Scan(&n))
	return n
}

func TestMigrationsAreAppliedOnce(t *testing.T) {
	forEachDriver(t, func(t *testing.T, db *sql.DB) {
		schema := []Migration{{1, "CREATE TABLE a (x)"}, {2, "INSERT INTO a VALUES (1)"}}
		require.NoError(t, MigrateSchema(db, schema[:1]))
		require.NoError(t, MigrateSchema(db, schema))
		require.NoError(t, MigrateSchema(db, schema))
		assert.Equal(t, 1, count(t, db, "SELECT count(*) FROM a"))
	})
}

func TestFailedMigrationLeavesNothingBehind(t *testing.T) {
	forEachDriver(t, func(t *testing.T, db *sql.DB) {
		first := Migration{1, "CREATE TABLE a (x)"}
		err := MigrateSchema(db, []Migration{first, {2, "CREATE TABLE b (x); INSERT INTO a VALUES (1); INSERT INTO missing VALUES (1);"}})
		require.ErrorContains(t, err, "missing")
		assert.Equal(t, 0, count(t, db, "SELECT count(*) FROM sqlite_master WHERE name = 'b'"))
		assert.Equal(t, 0, count(t, db, "SELECT count(*) FROM a"))

		// The next start with a corrected migration works.
		require.NoError(t, MigrateSchema(db, []Migration{first, {2, "CREATE TABLE b (x); INSERT INTO a VALUES (1);"}}))
		assert.Equal(t, 1, count(t, db, "SELECT count(*) FROM a"))
	})
}

const parentAndChild = `
	CREATE TABLE parent (id INTEGER PRIMARY KEY, name TEXT UNIQUE);
	CREATE TABLE child (id INTEGER PRIMARY KEY, parent_id INTEGER NOT NULL REFERENCES parent(id) ON DELETE CASCADE);
	INSERT INTO parent VALUES (1, 'a');
	INSERT INTO child VALUES (1, 1);`

func TestRebuildingATableKeepsTheRowsThatReferToIt(t *testing.T) {
	forEachDriver(t, func(t *testing.T, db *sql.DB) {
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
	})
}

func TestMigrationMayNotBreakReferences(t *testing.T) {
	forEachDriver(t, func(t *testing.T, db *sql.DB) {
		err := MigrateSchema(db, []Migration{{1, parentAndChild}, {2, "DELETE FROM parent"}})
		require.ErrorContains(t, err, "foreign key")
		assert.Equal(t, 1, count(t, db, "SELECT count(*) FROM parent"))
	})
}
