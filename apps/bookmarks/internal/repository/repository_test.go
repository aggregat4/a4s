package repository

import (
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/aggregat4/a4s/apps/bookmarks/internal/domain"
	"github.com/aggregat4/a4s/pkg/migrations"
	"github.com/aggregat4/a4s/pkg/sqlite"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Databases of v1.4.0 and older allow a URL only once for all users.
func TestUpgradeKeepsBookmarksAndAllowsAURLPerUser(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bookmarks.db")
	db, err := sqlite.Open(path)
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

	articles, err := store.FindReadLaterBookmarksWithContent("1", 3, 0)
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
	articles, err = store.FindReadLaterBookmarksWithContent("1", 3, 0)
	require.NoError(t, err)
	assert.Empty(t, articles)

	var indexes int
	require.NoError(t, store.db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type = 'index' AND name = 'bookmarks_created_idx' AND tbl_name = 'bookmarks'").Scan(&indexes))
	assert.Equal(t, 1, indexes)
}

// Until v2.0.0 the text of an article was deleted once its bookmark was too old
// for the feed.
func TestUpgradeBringsExpiredArticlesBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bookmarks.db")
	db, err := sqlite.Open(path)
	require.NoError(t, err)
	var before []migrations.Migration
	for _, migration := range bookmarkMigrations {
		if migration.SequenceId < 9 {
			before = append(before, migration)
		}
	}
	require.NoError(t, migrations.MigrateSchema(db, before))
	_, err = db.Exec(`
		INSERT INTO users (id, username) VALUES (1, 'alice');
		INSERT INTO bookmarks (id, user_id, url, private, readlater, created, updated) VALUES
			(1, 1, 'https://expired.example', 0, 1, 100, 100),
			(2, 1, 'https://kept.example', 0, 1, 200, 200),
			(3, 1, 'https://plain.example', 0, 0, 300, 300);
		INSERT INTO read_later (user_id, bookmark_id, retrieval_attempt_count, retrieval_status, content) VALUES (1, 2, 1, 0, 'Saved text');`)
	require.NoError(t, err)
	require.NoError(t, db.Close())

	var store Store
	require.NoError(t, store.InitAndVerifyDb(path))
	defer store.Close()

	waiting, err := store.GetBookmarksToDownload(3, 10)
	require.NoError(t, err)
	require.Len(t, waiting, 1)
	assert.Equal(t, "https://expired.example", waiting[0].Url)
	require.NoError(t, store.SaveBookmarkContent(waiting[0].Id, domain.ReadLaterBookmarkWithContent{}, "Text", 1))

	articles, err := store.FindReadLaterBookmarksWithContent("1", 3, 150)
	require.NoError(t, err)
	require.Len(t, articles, 1, "an old article does not come back to the feed")
	assert.Equal(t, "https://kept.example", articles[0].Url)
}

// Before version 13 only the type of a PDF was stored.
func TestUpgradeDownloadsPDFsAgain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bookmarks.db")
	db, err := sqlite.Open(path)
	require.NoError(t, err)
	var before []migrations.Migration
	for _, migration := range bookmarkMigrations {
		if migration.SequenceId < 13 {
			before = append(before, migration)
		}
	}
	require.NoError(t, migrations.MigrateSchema(db, before))
	_, err = db.Exec(`
		INSERT INTO users (id, username) VALUES (1, 'alice');
		INSERT INTO bookmarks (id, user_id, url, private, readlater, created, updated) VALUES
			(1, 1, 'https://a.example/pdf', 0, 1, 1, 1), (2, 1, 'https://a.example/video', 0, 1, 1, 1), (3, 1, 'https://a.example/text', 0, 1, 1, 1);
		INSERT INTO read_later (id, user_id, bookmark_id, retrieval_attempt_count, retrieval_status, content, content_type) VALUES
			(1, 1, 1, 5, 0, '', 'application/pdf'), (2, 1, 2, 1, 0, '', 'video/mp4'), (3, 1, 3, 1, 0, 'Text', 'text/html');`)
	require.NoError(t, err)
	require.NoError(t, db.Close())

	var store Store
	require.NoError(t, store.InitAndVerifyDb(path))
	defer store.Close()
	waiting, err := store.GetBookmarksToDownload(5, 10)
	require.NoError(t, err)
	require.Len(t, waiting, 1)
	assert.Equal(t, "https://a.example/pdf", waiting[0].Url)

	download := domain.ReadLaterBookmarkWithContent{ContentType: domain.PdfType, Pdf: []byte("%PDF-")}
	require.NoError(t, store.SaveBookmarkContent(1, download, "", 1))
	_, found, err := store.GetPdf(1)
	require.NoError(t, err)
	assert.True(t, found)
	require.NoError(t, store.DeleteBookmark("https://a.example/pdf", 1))
	_, found, err = store.GetPdf(1)
	require.NoError(t, err)
	assert.False(t, found, "the PDF is deleted with its bookmark")
}

func TestMarkingAgainRetriesAFailedDownload(t *testing.T) {
	var store Store
	require.NoError(t, store.InitAndVerifyDb(":memory:"))
	defer store.Close()
	user, err := store.FindOrCreateUser("somebody")
	require.NoError(t, err)
	mark := func(readLater bool) {
		require.NoError(t, store.AddOrUpdateBookmark(domain.Bookmark{URL: "https://a.example", Readlater: readLater}, user))
	}
	waiting := func() []domain.ReadLaterBookmark {
		articles, err := store.GetBookmarksToDownload(1, 10)
		require.NoError(t, err)
		return articles
	}
	mark(true)
	candidates, err := store.FindFeedCandidates()
	require.NoError(t, err)
	require.NoError(t, store.SaveFeedCandidate(candidates[0]))
	require.NoError(t, store.MarkBookmarkAsFailedToDownload(waiting()[0].Id, 1, time.Now()))
	require.Empty(t, waiting())

	mark(true)
	assert.Empty(t, waiting(), "editing a bookmark does not mark it again")
	mark(false)
	mark(true)
	assert.Len(t, waiting(), 1)
}
