package db

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Posts are sorted by the text of their date. A post without a date gets the
// time it was fetched, which used to be stored in the server's time zone and
// so sorted too late among the others, which are in UTC.
func TestPostsAreSortedByTimeWhateverTheirTimeZone(t *testing.T) {
	path := tempDBPath(t)
	store, err := NewStore(path)
	require.NoError(t, err)
	userID, err := store.GetOrCreateUser("sub", "iss")
	require.NoError(t, err)
	feedID, err := store.AddFeedForUser(userID, "https://example.com/feed.xml")
	require.NoError(t, err)

	// A database as earlier versions left it.
	for guid, date := range map[string]string{
		"07:00": "2026-07-01 07:00:00+00:00",
		"07:30": "2026-07-01 09:30:00.123456789+02:00",
		"08:00": "2026-07-01 08:00:00+00:00",
	} {
		_, err = store.db.Exec("INSERT INTO posts (feed_id, guid, title, link, published_at, content) VALUES (?, ?, ?, '', ?, '')", feedID, guid, guid, date)
		require.NoError(t, err)
	}
	_, err = store.db.Exec("DELETE FROM migrations WHERE sequence_id = 7")
	require.NoError(t, err)
	require.NoError(t, store.Close())

	store, err = NewStore(path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	berlin := time.FixedZone("CEST", 2*60*60)
	at := time.Date(2026, 7, 1, 9, 45, 0, 0, berlin)
	require.NoError(t, store.AddPost(feedID, "07:45", "07:45", "", at, ""))

	posts, err := store.GetFeedPosts(feedID, userID, 10)
	require.NoError(t, err)
	var titles []string
	for _, post := range posts {
		titles = append(titles, post.Title)
		assert.Equal(t, post.Title, post.PublishedAt.UTC().Format("15:04"))
	}
	assert.Equal(t, []string{"08:00", "07:45", "07:30", "07:00"}, titles)
}
