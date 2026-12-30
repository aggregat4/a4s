package crawler

import (
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/aggregat4/a4s/apps/bookmarks/internal/domain"
	"github.com/aggregat4/a4s/apps/bookmarks/internal/repository"
	"github.com/stretchr/testify/require"
)

// The age of the bookmark says nothing about when somebody wants to read it.
func TestAnOldBookmarkCanBeReadLater(t *testing.T) {
	var store repository.Store
	require.NoError(t, store.InitAndVerifyDb(filepath.Join(t.TempDir(), "bookmarks.db")))
	defer store.Close()
	user, err := store.FindOrCreateUser("somebody")
	require.NoError(t, err)
	// The crawler refuses this address without a request.
	old := domain.Bookmark{URL: "http://127.0.0.1/", Title: "Old", Created: time.Now().AddDate(-3, 0, 0)}
	require.NoError(t, store.SaveBookmarks(user, []domain.Bookmark{old}))
	old.Readlater = true
	require.NoError(t, store.AddOrUpdateBookmark(old, user))

	defer start(&Crawler{Store: &store, Config: domain.Configuration{
		MaxContentDownloadAttempts:       1,
		MaxContentDownloadTimeoutSeconds: 5,
		MaxContentDownloadSizeBytes:      1 << 20,
		MaxBookmarksToDownload:           10,
		FeedCrawlingIntervalSeconds:      1,
	}})()

	require.Eventually(t, func() bool {
		articles, err := store.FindReadLaterBookmarksWithContent(strconv.Itoa(user), 1, 0)
		require.NoError(t, err)
		return len(articles) == 1
	}, 5*time.Second, 20*time.Millisecond, "the crawler never tried the article")
}
