package crawler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aggregat4/a4s/apps/bookmarks/internal/domain"
	"github.com/aggregat4/a4s/apps/bookmarks/internal/repository"

	"github.com/aggregat4/a4s/pkg/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// start runs the crawler and returns the function that stops it.
func start(crawler *Crawler) (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		crawler.Run(ctx)
	}()
	return func() {
		cancel()
		<-done
	}
}

// Anybody with an account can bookmark any address, and what the crawler reads
// there ends up in their feed.
func TestCrawlerDoesNotReadInternalPages(t *testing.T) {
	var requests atomic.Int32
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte("<html><body><article><p>" + strings.Repeat("An internal secret, that nobody may read. ", 40) + "</p></article></body></html>"))
	}))
	defer internal.Close()

	var store repository.Store
	require.NoError(t, store.InitAndVerifyDb(filepath.Join(t.TempDir(), "bookmarks.db")))
	defer store.Close()
	user, err := store.FindOrCreateUser("somebody")
	require.NoError(t, err)
	require.NoError(t, store.AddOrUpdateBookmark(domain.Bookmark{URL: internal.URL, Title: "Internal", Readlater: true}, user))

	crawler := Crawler{Store: &store, Config: domain.Configuration{
		MaxContentDownloadAttempts:       1,
		MaxContentDownloadTimeoutSeconds: 5,
		MaxContentDownloadSizeBytes:      1 << 20,
		MaxBookmarksToDownload:           10,
		FeedCrawlingIntervalSeconds:      1,
		MonthsToAddToFeed:                1,
	}}
	defer start(&crawler)()

	// Once there is nothing left to download, the crawler has tried the page.
	var articles []domain.ReadLaterBookmarkWithContent
	require.Eventually(t, func() bool {
		waiting, err := store.GetBookmarksToDownload(1, 10)
		require.NoError(t, err)
		articles, err = store.FindReadLaterBookmarksWithContent(strconv.Itoa(user), 1)
		require.NoError(t, err)
		return len(waiting) == 0 && len(articles) == 1
	}, 10*time.Second, 20*time.Millisecond)
	assert.False(t, articles[0].SuccessfullyRetrieved)
	assert.NotContains(t, articles[0].Content, "internal secret")
	assert.Zero(t, requests.Load())
}

// The crawler runs inside the server, so a panic in it stops everything.
func TestCrawlerCarriesOnAfterDatabaseErrors(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "bookmarks.db")
	var store repository.Store
	require.NoError(t, store.InitAndVerifyDb(filename))
	defer store.Close()
	user, err := store.FindOrCreateUser("somebody")
	require.NoError(t, err)
	for _, path := range []string{"/1", "/2", "/3"} {
		// The crawler refuses this address without a request.
		require.NoError(t, store.AddOrUpdateBookmark(domain.Bookmark{URL: "http://127.0.0.1" + path, Title: path, Readlater: true}, user))
	}

	db, err := sqlite.Open(filename)
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec(`
		CREATE TRIGGER fail_insert BEFORE INSERT ON read_later WHEN NEW.bookmark_id = 1
		BEGIN SELECT RAISE(ABORT, 'broken on purpose'); END;
		CREATE TRIGGER fail_update BEFORE UPDATE ON read_later WHEN NEW.bookmark_id = 2
		BEGIN SELECT RAISE(ABORT, 'broken on purpose'); END;`)
	require.NoError(t, err)
	tried := func(want int) func() bool {
		return func() bool {
			var count int
			require.NoError(t, db.QueryRow("SELECT count(*) FROM read_later WHERE retrieval_attempt_count = 1").Scan(&count))
			return count == want
		}
	}

	crawler := Crawler{Store: &store, Config: domain.Configuration{
		MaxContentDownloadAttempts:       1,
		MaxContentDownloadTimeoutSeconds: 5,
		MaxContentDownloadSizeBytes:      1 << 20,
		MaxBookmarksToDownload:           10,
		FeedCrawlingIntervalSeconds:      1,
		MonthsToAddToFeed:                1,
	}}
	defer start(&crawler)()

	require.Eventually(t, tried(1), 10*time.Second, 20*time.Millisecond, "the other bookmarks wait for the broken ones")
	_, err = db.Exec("DROP TRIGGER fail_insert; DROP TRIGGER fail_update;")
	require.NoError(t, err)
	require.Eventually(t, tried(3), 10*time.Second, 20*time.Millisecond, "the failed bookmarks are not tried again")
}
