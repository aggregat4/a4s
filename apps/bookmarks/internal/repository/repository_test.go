package repository

import (
	"database/sql"
	"math"
	"path/filepath"
	"testing"

	"github.com/aggregat4/a4s/apps/bookmarks/internal/domain"
	"github.com/aggregat4/a4s/pkg/migrations"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Databases of v1.4.0 and older allow a URL only once for all users.
func TestUpgradeKeepsBookmarksAndAllowsAURLPerUser(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bookmarks.db")
	db, err := sql.Open("sqlite3", "file:"+path+"?_foreign_keys=on")
	require.NoError(t, err)
	require.NoError(t, migrations.MigrateSchema(db, bookmarkMigrations[:5]))
	_, err = db.Exec(`
		INSERT INTO users (id, username, last_update, feed_id) VALUES (1, 'alice', 1, 'feed-a'), (2, 'bob', 1, 'feed-b');
		INSERT INTO bookmarks (id, user_id, url, title, description, tags, private, readlater, created, updated) VALUES
			(3, 1, 'https://a.example', 'First', 'alpha', 'x', 1, 0, 100, 200),
			(7, 1, 'https://b.example', 'Second', 'beta', 'y', 0, 1, 101, 201);
		INSERT INTO read_later (user_id, bookmark_id, retrieval_attempt_count, retrieval_status, title, content) VALUES (1, 7, 1, 0, 'Article', 'Saved text');`)
	require.NoError(t, err)
	require.NoError(t, db.Close())

	var store Store
	require.NoError(t, store.InitAndVerifyDb(path))
	defer store.Close()

	search := func(query string, user int) []domain.Bookmark {
		bookmarks, err := store.GetBookmarks(query, domain.DirectionRight, user, math.MaxInt64, 10)
		require.NoError(t, err)
		return bookmarks
	}
	all := search("", 1)
	require.Len(t, all, 2)
	second, first := all[0], all[1]
	assert.Equal(t, "https://b.example", second.URL)
	assert.True(t, second.Readlater)
	assert.Equal(t, "First alpha x", first.Title+" "+first.Description+" "+first.Tags)
	assert.True(t, first.Private)
	assert.EqualValues(t, 100, first.Created.Unix())
	assert.EqualValues(t, 200, first.Updated.Unix())

	articles, err := store.FindReadLaterBookmarksWithContent("1", 3)
	require.NoError(t, err)
	require.Len(t, articles, 1)
	assert.Equal(t, "https://b.example", articles[0].Url)
	assert.Equal(t, "Saved text", articles[0].Content)

	// The search index still follows additions, changes and deletions.
	assert.Len(t, search("alpha", 1), 1)
	require.NoError(t, store.AddOrUpdateBookmark(domain.Bookmark{URL: "https://a.example", Title: "gamma"}, 1))
	assert.Empty(t, search("alpha", 1))
	require.NoError(t, store.AddOrUpdateBookmark(domain.Bookmark{URL: "https://a.example", Title: "gamma"}, 2))
	assert.Len(t, search("gamma", 1), 1)
	assert.Len(t, search("gamma", 2), 1)
	require.NoError(t, store.DeleteBookmark("https://a.example", 2))
	assert.Empty(t, search("gamma", 2))
	assert.Len(t, search("gamma", 1), 1)

	// Deleting a bookmark still deletes its article.
	require.NoError(t, store.DeleteBookmark("https://b.example", 1))
	articles, err = store.FindReadLaterBookmarksWithContent("1", 3)
	require.NoError(t, err)
	assert.Empty(t, articles)

	var indexes int
	require.NoError(t, store.db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type = 'index' AND name = 'bookmarks_created_idx' AND tbl_name = 'bookmarks'").Scan(&indexes))
	assert.Equal(t, 1, indexes)
}
