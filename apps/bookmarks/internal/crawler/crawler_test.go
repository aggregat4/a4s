package crawler

import (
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

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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

	quit := make(chan struct{})
	defer close(quit)
	crawler := Crawler{Store: &store, Config: domain.Configuration{
		MaxContentDownloadAttempts:       1,
		MaxContentDownloadTimeoutSeconds: 5,
		MaxContentDownloadSizeBytes:      1 << 20,
		MaxBookmarksToDownload:           10,
		FeedCrawlingIntervalSeconds:      1,
		MonthsToAddToFeed:                1,
	}}
	crawler.Run(quit)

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
