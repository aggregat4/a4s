package crawler

import (
	"bytes"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aggregat4/a4s/apps/bookmarks/internal/domain"
	"github.com/aggregat4/a4s/apps/bookmarks/internal/repository"
	"github.com/microcosm-cc/bluemonday"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTheImagesOfAnArticleAreStored(t *testing.T) {
	var picture bytes.Buffer
	require.NoError(t, png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 40, 30))))
	mux := http.NewServeMux()
	paragraph := "<p>" + strings.Repeat("A long sentence, with commas, that is worth reading. ", 20) + "</p>"
	mux.HandleFunc("GET /short", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/blog/article", http.StatusFound)
	})
	mux.HandleFunc("GET /blog/article", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<html><body><article>" + paragraph + `<p><img src="good.png"></p>` + paragraph +
			`<p><img src="missing.png"></p><p><img src="page.png"></p><p><img src="large.png"></p>` + paragraph + "</article></body></html>"))
	})
	mux.HandleFunc("GET /blog/good.png", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(picture.Bytes()) })
	mux.HandleFunc("GET /blog/page.png", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("<html><script>alert(1)</script></html>"))
	})
	mux.HandleFunc("GET /blog/large.png", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(append(picture.Bytes(), make([]byte, 5000)...))
	})
	site := httptest.NewServer(mux)
	defer site.Close()

	var store repository.Store
	require.NoError(t, store.InitAndVerifyDb(filepath.Join(t.TempDir(), "bookmarks.db")))
	defer store.Close()
	user, err := store.FindOrCreateUser("somebody")
	require.NoError(t, err)
	require.NoError(t, store.AddOrUpdateBookmark(domain.Bookmark{URL: site.URL + "/short", Readlater: true}, user))

	config := domain.Configuration{
		MaxContentDownloadAttempts:  2,
		MaxContentDownloadSizeBytes: 1 << 20,
		MaxImageSizeBytes:           4000,
		MaxBookmarksToDownload:      10,
	}
	// The usual client refuses local addresses.
	require.NoError(t, findNewFeedCandidates(&store))
	require.NoError(t, downloadNewReadLaterItems(t.Context(), &store, site.Client(), bluemonday.UGCPolicy(), config))
	require.NoError(t, examineArticles(&store))
	waiting, err := store.GetImagesToDownload(2, 10)
	require.NoError(t, err)
	require.Len(t, waiting, 4)
	assert.Equal(t, site.URL+"/blog/good.png", waiting[0].Url, "relative to where the redirect led")
	require.NoError(t, downloadImages(t.Context(), &store, site.Client(), config))

	stored, found, err := store.GetImage(user, 1, waiting[0].Id)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, domain.StoredImage{ContentType: "image/png", Width: 40, Height: 30, Data: picture.Bytes()}, stored)

	for attempt := range 2 {
		waiting, err = store.GetImagesToDownload(2, 10)
		require.NoError(t, err)
		require.Len(t, waiting, []int{3, 0}[attempt], "failed images have as many attempts as articles")
		require.NoError(t, downloadImages(t.Context(), &store, site.Client(), config))
	}

	require.NoError(t, store.DeleteBookmark(site.URL+"/short", user))
	_, found, err = store.GetImage(user, 1, 1)
	require.NoError(t, err)
	assert.False(t, found, "the images are deleted with the bookmark")
}

// Its text would be kept as the article.
func TestAnErrorPageIsNotAnArticle(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "<p>"+strings.Repeat("Please try again later, thank you. ", 40)+"</p>", http.StatusServiceUnavailable)
	}))
	defer site.Close()
	_, err := downloadContent(t.Context(), site.URL, site.Client(), 1<<20)
	assert.ErrorContains(t, err, "503")
}

func TestImageTypes(t *testing.T) {
	assert.Equal(t, "image/avif", imageType([]byte("\x00\x00\x00\x1cftypavif\x00\x00"), ""))
	assert.Equal(t, "image/svg+xml", imageType([]byte("<svg/>"), "image/svg+xml; charset=utf-8"))
	assert.Empty(t, imageType([]byte("<html></html>"), "image/png"))
	assert.Empty(t, imageType(nil, ""))
}
