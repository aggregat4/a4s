package crawler

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aggregat4/a4s/apps/bookmarks/internal/domain"
	"github.com/aggregat4/a4s/apps/bookmarks/internal/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	pageLimit = 100_000
	pdfLimit  = 200_000
)

var longPage = "<html><body><article><p>" + strings.Repeat("A long sentence, with commas, that is worth reading. ", 40) + "</p></article></body></html>"

// site serves pages and counts the requests for each path.
type site struct {
	*httptest.Server
	requests map[string]int
}

func newSite(t *testing.T, handler http.HandlerFunc) *site {
	s := &site{requests: map[string]int{}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.requests[r.URL.Path]++
		handler(w, r)
	}))
	t.Cleanup(s.Close)
	return s
}

// crawlOnce crawls for bookmarks of these pages, and returns the store.
func (s *site) crawlOnce(t *testing.T, paths ...string) *repository.Store {
	t.Helper()
	var store repository.Store
	require.NoError(t, store.InitAndVerifyDb(filepath.Join(t.TempDir(), "bookmarks.db")))
	t.Cleanup(store.Close)
	user, err := store.FindOrCreateUser("somebody")
	require.NoError(t, err)
	for _, path := range paths {
		require.NoError(t, store.AddOrUpdateBookmark(domain.Bookmark{URL: s.URL + path, Readlater: true}, user))
	}
	crawler := Crawler{Store: &store, Config: domain.Configuration{
		MaxContentDownloadAttempts: 3, MaxContentDownloadSizeBytes: pageLimit, MaxImageSizeBytes: pageLimit, MaxPdfSizeBytes: pdfLimit, MaxBookmarksToDownload: 10,
	}}
	crawler.crawl(t.Context(), newFetcher(s.Client(), "test", 0))
	return &store
}

func storedArticle(t *testing.T, store *repository.Store, id int64) domain.Article {
	t.Helper()
	result, _, found, err := store.GetArticle(1, id, 3)
	require.NoError(t, err)
	require.True(t, found)
	return result
}

func TestAnOverloadedSiteIsLeftAlone(t *testing.T) {
	s := newSite(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "7200")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	store := s.crawlOnce(t, "/1", "/2", "/3")
	total := 0
	for _, count := range s.requests {
		total += count
	}
	assert.Equal(t, 1, total, "the first answer counts for the whole site")
	waiting, err := store.GetBookmarksToDownload(3, 10)
	require.NoError(t, err)
	assert.Empty(t, waiting, "nothing is tried before the time is up")
	for id := range int64(3) {
		assert.False(t, storedArticle(t, store, id+1).Finished, "they are all tried again")
	}
}

func TestOnlyFailuresThatMayPassAreTriedAgain(t *testing.T) {
	for status, finished := range map[int]bool{404: true, 403: true, 410: true, 408: false, 500: false, 502: false, 503: false} {
		s := newSite(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(longPage))
		})
		stored := storedArticle(t, s.crawlOnce(t, "/"), 1)
		assert.Equal(t, finished, stored.Finished, status)
		assert.False(t, stored.HasText, "%d: an error page is not the article", status)
	}
}

func TestAPageIsNotCutOff(t *testing.T) {
	s := newSite(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(longPage + strings.Repeat(" ", pageLimit)))
	})
	assert.False(t, storedArticle(t, s.crawlOnce(t, "/"), 1).HasText)
}

func TestPDFsAreStored(t *testing.T) {
	const file = "%PDF-1.7 and so on"
	types := map[string][]string{
		"/declared":   {"application/pdf"},
		"/parameter":  {"application/pdf;charset=UTF-8"},
		"/old":        {"application/x-pdf"},
		"/bytes":      {"application/octet-stream"},
		"/undeclared": nil,
	}
	s := newSite(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header()["Content-Type"] = types[r.URL.Path]
		_, _ = w.Write([]byte(file))
	})
	for path := range types {
		store := s.crawlOnce(t, path)
		stored := storedArticle(t, store, 1)
		assert.True(t, stored.Finished, path)
		assert.True(t, stored.HasPdf, path)
		assert.True(t, stored.Readable(), path)
		data, found, err := store.GetPdf(1)
		require.NoError(t, err)
		assert.True(t, found, path)
		assert.Equal(t, file, string(data), path)
	}
}

func TestPDFsHaveALimitOfTheirOwn(t *testing.T) {
	s := newSite(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		size := pageLimit + 1
		if r.URL.Path == "/large" {
			size = pdfLimit + 1
		}
		_, _ = w.Write([]byte("%PDF-" + strings.Repeat(" ", size-5)))
	})
	store := s.crawlOnce(t, "/", "/large")
	for id := range int64(2) {
		stored := storedArticle(t, store, id+1)
		assert.True(t, stored.Finished)
		assert.Equal(t, strings.HasSuffix(stored.Url, "/large"), !stored.Readable(), stored.Url)
	}
}

func TestOtherFilesAreLeftOnTheirSite(t *testing.T) {
	s := newSite(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write([]byte("a video"))
	})
	stored := storedArticle(t, s.crawlOnce(t, "/"), 1)
	assert.True(t, stored.Finished)
	assert.False(t, stored.Readable())
}

// Some sites redirect until they get their cookie back, or refuse clients that
// do not send what browsers do.
func TestRequestsHaveWhatSitesExpect(t *testing.T) {
	s := newSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/picture" {
			if r.Referer() != "http://"+r.Host+"/article" {
				w.WriteHeader(http.StatusForbidden)
			}
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = w.Write([]byte("<svg/>"))
			return
		}
		if _, err := r.Cookie("seen"); err != nil {
			http.SetCookie(w, &http.Cookie{Name: "seen", Value: "1"})
			http.Redirect(w, r, r.URL.Path, http.StatusFound)
			return
		}
		if r.UserAgent() != "test" || !strings.Contains(r.Header.Get("Accept"), "text/html") || r.Header.Get("Accept-Language") == "" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(strings.Replace(longPage, "</p>", `</p><p><img src="/picture"></p>`, 1)))
	})
	store := s.crawlOnce(t, "/article")
	assert.True(t, storedArticle(t, store, 1).Readable())
	images, err := store.GetArticleImages(1)
	require.NoError(t, err)
	assert.Len(t, images, 1)
}

func TestRequestsToASiteAreSpaced(t *testing.T) {
	s := newSite(t, func(http.ResponseWriter, *http.Request) {})
	fetcher := newFetcher(s.Client(), "test", 100*time.Millisecond)
	started := time.Now()
	for range 3 {
		_, err := fetcher.fetch(t.Context(), fetchRequest{address: s.URL, maxBytes: func(string) int { return 10 }})
		require.NoError(t, err)
	}
	assert.GreaterOrEqual(t, time.Since(started), 200*time.Millisecond)
}

func TestRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	for value, want := range map[string]time.Duration{
		"":                              0,
		"soon":                          0,
		"-5":                            0,
		"120":                           2 * time.Minute,
		"9223372036854775807":           maxRetryAfter,
		"Wed, 30 Dec 2026 13:00:00 GMT": time.Hour,
		"Wed, 30 Dec 2026 11:00:00 GMT": 0,
		"Fri, 30 Dec 2095 11:00:00 GMT": maxRetryAfter,
	} {
		assert.Equal(t, want, retryAfter(http.Header{"Retry-After": {value}}, now), value)
	}
}

func TestNextAttempt(t *testing.T) {
	now := time.Now()
	attempts, next := nextAttempt(hostPausedError{now.Add(time.Hour)}, 1, 5, now)
	assert.Equal(t, 1, attempts, "there was no attempt")
	assert.Equal(t, now.Add(time.Hour), next)

	attempts, _ = nextAttempt(fmt.Errorf("wrapped: %w", permanentError{errors.New("gone")}), 0, 5, now)
	assert.Equal(t, 5, attempts)

	attempts, next = nextAttempt(retryAfterError{errors.New("busy"), now.Add(48 * time.Hour)}, 0, 5, now)
	assert.Equal(t, 1, attempts)
	assert.Equal(t, now.Add(48*time.Hour), next)

	for failed, wait := range []time.Duration{5 * time.Minute, 30 * time.Minute, 3 * time.Hour, 18 * time.Hour, 24 * time.Hour, 24 * time.Hour} {
		attempts, next = nextAttempt(errors.New("timeout"), failed, 99, now)
		assert.Equal(t, failed+1, attempts)
		assert.GreaterOrEqual(t, next.Sub(now), wait)
		assert.LessOrEqual(t, next.Sub(now), wait+wait/10)
	}
}

func TestReferrer(t *testing.T) {
	for _, c := range [][3]string{
		{"https://a.example/x?y#z", "https://a.example/i.png", "https://a.example/x?y"},
		{"https://a.example/x", "https://cdn.example/i.png", "https://a.example/"},
		{"https://a.example/x", "http://a.example/i.png", ""},
		{"", "https://a.example/", ""},
	} {
		target, err := url.Parse(c[1])
		require.NoError(t, err)
		assert.Equal(t, c[2], referrerFor(c[0], target))
	}
}
