package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aggregat4/a4s/apps/bookmarks/internal/article"
	"github.com/aggregat4/a4s/apps/bookmarks/internal/domain"
	"github.com/aggregat4/a4s/pkg/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// get requests a page as the user with this subject.
func (ts *TestServer) get(t *testing.T, subject, path string) *httptest.ResponseRecorder {
	t.Helper()
	return ts.request(t, subject, httptest.NewRequest(http.MethodGet, path, nil))
}

func (ts *TestServer) request(t *testing.T, subject string, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	user, err := UserForSubject(ts.Store, subject)
	require.NoError(t, err)
	login := httptest.NewRecorder()
	require.NoError(t, ts.Sessions.StartSession(login, httptest.NewRequest(http.MethodGet, "/", nil), user))
	req.Header.Set("Cookie", login.Result().Cookies()[0].String())
	rec := httptest.NewRecorder()
	ts.Server.ServeHTTP(rec, req)
	return rec
}

// addArticle adds article 1 for the test user, with image 1.
func (ts *TestServer) addArticle(t *testing.T) {
	t.Helper()
	const picture = "https://example.com/picture.svg"
	ts.save(t, "https://www.example.com/article", true)
	ts.download(t, `<p>The text</p><img src="`+picture+`">`)
	require.NoError(t, ts.Store.SaveArticleContents(1, article.Contents{Length: 8, Words: 2, Images: []string{picture}}))
	require.NoError(t, ts.Store.SaveImage(1, domain.StoredImage{ContentType: "image/svg+xml", Data: []byte("<svg/>")}))
}

func TestOnlyTheOwnerReachesAnArticle(t *testing.T) {
	ts := setupTestServer(t)
	defer ts.cleanup()
	ts.addArticle(t)
	for _, path := range []string{"/articles/1", "/articles/1/images/1", "/articles/1/position"} {
		assert.Equal(t, http.StatusOK, ts.get(t, "test-user", path).Code, path)
		assert.Equal(t, http.StatusNotFound, ts.get(t, "somebody-else", path).Code, path)
		signedOut := httptest.NewRecorder()
		ts.Server.ServeHTTP(signedOut, httptest.NewRequest(http.MethodGet, path, nil))
		assert.Equal(t, http.StatusFound, signedOut.Code, path)
	}
	assert.NotContains(t, ts.get(t, "somebody-else", "/readlater").Body.String(), "example.com/article")

	send := func(path, form, subject, site string) int {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Sec-Fetch-Site", site)
		return ts.request(t, subject, req).Code
	}
	changes := map[string]string{"/articles/1/position": "position=5", "/articles/1/read": "read=true"}
	for path, form := range changes {
		assert.Equal(t, http.StatusNotFound, send(path, form, "somebody-else", "same-origin"), path)
		assert.Equal(t, http.StatusForbidden, send(path, form, "test-user", "cross-site"), path)
	}
	stored, _, _, err := ts.Store.GetArticle(ts.TestUserID, 1, 3)
	require.NoError(t, err)
	assert.False(t, stored.Read)
	assert.Zero(t, stored.Position)
	for path, form := range changes {
		assert.Less(t, send(path, form, "test-user", "same-origin"), 400, path)
	}
	stored, _, _, err = ts.Store.GetArticle(ts.TestUserID, 1, 3)
	require.NoError(t, err)
	assert.True(t, stored.Read)
	assert.Equal(t, 5, stored.Position)
	assert.Equal(t, http.StatusBadRequest, ts.post(t, "/articles/1/position", url.Values{"position": {"-1"}}).Code)
}

func TestReadArticlesLeaveTheFeed(t *testing.T) {
	ts := setupTestServer(t)
	defer ts.cleanup()
	ts.addArticle(t)
	assert.Contains(t, ts.feed(t), "https://example.com/picture.svg", "feed readers cannot sign in to get the stored image")

	ts.post(t, "/articles/1/read", url.Values{"read": {"true"}})
	assert.NotContains(t, ts.feed(t), "<item>")
	ts.post(t, "/articles/1/read", url.Values{"read": {"false"}})
	assert.Contains(t, ts.feed(t), "<item>")
}

func TestScriptsRunOnlyOnTheArticlePage(t *testing.T) {
	ts := setupTestServer(t)
	defer ts.cleanup()
	ts.addArticle(t)
	policy := func(path string) string {
		return ts.get(t, "test-user", path).Header().Get("Content-Security-Policy")
	}
	assert.Contains(t, policy("/readlater"), "script-src 'none'")
	assert.Contains(t, policy("/articles/1"), "script-src 'self'")
	image := policy("/articles/1/images/1")
	assert.Contains(t, image, "default-src 'none'")
	assert.Contains(t, image, "sandbox")
}

func TestArticlesWithoutTextLeadToTheirSite(t *testing.T) {
	ts := setupTestServer(t)
	defer ts.cleanup()
	ts.save(t, "https://example.com/article", true)
	candidates, err := ts.Store.FindFeedCandidates()
	require.NoError(t, err)
	require.NoError(t, ts.Store.SaveFeedCandidate(candidates[0]))
	assert.Contains(t, ts.get(t, "test-user", "/readlater").Body.String(), "Not downloaded yet")

	require.NoError(t, ts.Store.MarkBookmarkAsFailedToDownload(1, 3, time.Now()))
	page := ts.get(t, "test-user", "/readlater").Body.String()
	assert.Contains(t, page, "Could not be downloaded")
	assert.Contains(t, page, `<a href="https://example.com/article">`)

	require.NoError(t, ts.Store.SaveBookmarkContent(1, domain.ReadLaterBookmarkWithContent{RetrievalTime: time.Now(), ContentType: "video/mp4"}, "", 1))
	page = ts.get(t, "test-user", "/readlater").Body.String()
	assert.Contains(t, page, "Only on the original site")
	assert.NotContains(t, page, "/readlater/downloads", "there is nothing left to download")
}

func TestDownloadsAreTriedAgain(t *testing.T) {
	ts := setupTestServer(t)
	defer ts.cleanup()
	for _, name := range []string{"stored", "failed", "failed-too", "failing", "read"} {
		ts.save(t, "https://example.com/"+name, true)
	}
	candidates, err := ts.Store.FindFeedCandidates()
	require.NoError(t, err)
	for _, candidate := range candidates {
		require.NoError(t, ts.Store.SaveFeedCandidate(candidate))
	}
	articles, err := ts.Store.FindArticles(ts.TestUserID, 3, 0)
	require.NoError(t, err)
	ids := map[string]int64{}
	for _, article := range articles {
		ids[strings.TrimPrefix(article.Url, "https://example.com/")] = article.Id
	}
	next := time.Date(2090, 5, 2, 9, 33, 0, 0, time.Local)
	require.NoError(t, ts.Store.SaveBookmarkContent(uint64(ids["stored"]), domain.ReadLaterBookmarkWithContent{RetrievalTime: time.Now()}, "<p>Text</p>", 1))
	for name, attempts := range map[string]int{"failed": 3, "failed-too": 3, "failing": 2, "read": 3} {
		require.NoError(t, ts.Store.MarkBookmarkAsFailedToDownload(uint64(ids[name]), attempts, next))
	}
	_, err = ts.Store.SetArticleRead(ts.TestUserID, ids["read"], true)
	require.NoError(t, err)
	due := func() (addresses []string) {
		waiting, err := ts.Store.GetBookmarksToDownload(3, 10)
		require.NoError(t, err)
		for _, bookmark := range waiting {
			addresses = append(addresses, strings.TrimPrefix(bookmark.Url, "https://example.com/"))
		}
		return addresses
	}
	path := func(name string) string { return "/articles/" + strconv.FormatInt(ids[name], 10) + "/download" }
	send := func(path, subject, site string) int {
		req := httptest.NewRequest(http.MethodPost, path, nil)
		req.Header.Set("Sec-Fetch-Site", site)
		return ts.request(t, subject, req).Code
	}

	page := ts.get(t, "test-user", "/readlater/downloads")
	assert.Equal(t, "no-store", page.Header().Get("Cache-Control"))
	assert.Contains(t, page.Body.String(), "Tried 2 times")
	assert.Contains(t, page.Body.String(), "2090-05-02 09:33")
	assert.NotContains(t, page.Body.String(), "example.com/read\"", "it is not on the list to read any more")
	assert.NotContains(t, ts.get(t, "somebody-else", "/readlater/downloads").Body.String(), "example.com/")

	assert.Equal(t, http.StatusNotFound, send(path("failed"), "somebody-else", "same-origin"))
	assert.Equal(t, http.StatusForbidden, send(path("failed"), "test-user", "cross-site"))
	assert.Equal(t, http.StatusForbidden, send("/readlater/downloads", "test-user", "cross-site"))
	assert.Equal(t, http.StatusSeeOther, send("/readlater/downloads", "somebody-else", "same-origin"))
	assert.Empty(t, due())

	assert.Equal(t, http.StatusSeeOther, send(path("failing"), "test-user", "same-origin"))
	assert.Equal(t, http.StatusSeeOther, send(path("stored"), "test-user", "same-origin"), "it was downloaded in the meantime")
	assert.Equal(t, []string{"failing"}, due())
	assert.Equal(t, http.StatusSeeOther, send("/readlater/downloads", "test-user", "same-origin"))
	assert.ElementsMatch(t, []string{"failing", "failed", "failed-too"}, due())
}

func TestTheReadingListIsOrderedByWhenArticlesWereAdded(t *testing.T) {
	ts := setupTestServer(t)
	defer ts.cleanup()
	added := map[string]time.Time{
		"https://example.com/older": time.Date(2025, 3, 1, 12, 0, 0, 0, time.Local),
		"https://example.com/newer": time.Date(2026, 5, 2, 12, 0, 0, 0, time.Local),
	}
	// The older one is saved last, so only the date can put them in order.
	ts.save(t, "https://example.com/newer", true)
	ts.save(t, "https://example.com/older", true)
	candidates, err := ts.Store.FindFeedCandidates()
	require.NoError(t, err)
	for _, candidate := range candidates {
		require.NoError(t, ts.Store.SaveFeedCandidate(candidate))
	}
	db, err := sqlite.Open(ts.DBPath)
	require.NoError(t, err)
	defer db.Close()
	for address, date := range added {
		_, err := db.Exec("UPDATE read_later SET added = ? WHERE bookmark_id = (SELECT id FROM bookmarks WHERE url = ?)", date.Unix(), address)
		require.NoError(t, err)
	}

	for path, newestIsFirst := range map[string]bool{
		"/readlater":              true,
		"/readlater?order=newest": true,
		"/readlater?order=oldest": false,
		"/readlater?order=other":  true,
	} {
		page := ts.get(t, "test-user", path).Body.String()
		assert.Contains(t, page, "Added 2025-03-01")
		assert.Contains(t, page, "Added 2026-05-02")
		assert.Equal(t, newestIsFirst, strings.Index(page, "/newer") < strings.Index(page, "/older"), path)
	}
}

const testPdf = "%PDF-1.7 and so on"

// addPdf adds a PDF as article 1 for the test user.
func (ts *TestServer) addPdf(t *testing.T) {
	t.Helper()
	ts.save(t, "https://www.example.com/papers/a%20paper.pdf", true)
	candidates, err := ts.Store.FindFeedCandidates()
	require.NoError(t, err)
	require.NoError(t, ts.Store.SaveFeedCandidate(candidates[0]))
	require.NoError(t, ts.Store.SaveBookmarkContent(1, domain.ReadLaterBookmarkWithContent{
		RetrievalTime: time.Now(), ContentType: domain.PdfType, Pdf: []byte(testPdf)}, "", 1))
}

func TestOnlyTheOwnerReachesAPDF(t *testing.T) {
	ts := setupTestServer(t)
	defer ts.cleanup()
	ts.addPdf(t)
	file := ts.get(t, "test-user", "/articles/1/pdf")
	assert.Equal(t, testPdf, file.Body.String())
	assert.Equal(t, "application/pdf", file.Header().Get("Content-Type"))
	assert.Equal(t, `attachment; filename="a paper.pdf"`, file.Header().Get("Content-Disposition"))
	assert.Equal(t, http.StatusNotFound, ts.get(t, "somebody-else", "/articles/1/pdf").Code)

	pages := func(subject, count string) int {
		req := httptest.NewRequest(http.MethodPost, "/articles/1/pages", strings.NewReader("pages="+count))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		return ts.request(t, subject, req).Code
	}
	assert.Equal(t, http.StatusNotFound, pages("somebody-else", "7"))
	assert.Equal(t, http.StatusBadRequest, pages("test-user", "0"))
	assert.Equal(t, http.StatusNoContent, pages("test-user", "40"))
	assert.Contains(t, ts.get(t, "test-user", "/readlater").Body.String(), "PDF · 40 pages")
	ts.post(t, "/articles/1/position", url.Values{"position": {"11500"}})
	assert.Contains(t, ts.get(t, "test-user", "/readlater").Body.String(), "PDF · page 12 of 40")
	assert.Contains(t, ts.get(t, "test-user", "/bookmarks").Body.String(), "/articles/1")
}

func TestThePagesOfAnArticleWithTextCannotBeSet(t *testing.T) {
	ts := setupTestServer(t)
	defer ts.cleanup()
	ts.addArticle(t)
	assert.Equal(t, http.StatusNotFound, ts.get(t, "test-user", "/articles/1/pdf").Code)
	assert.Equal(t, http.StatusNotFound, ts.post(t, "/articles/1/pages", url.Values{"pages": {"7"}}).Code)
}

func TestTheNameOfAPDF(t *testing.T) {
	for address, want := range map[string]string{
		"https://example.com/a.PDF":             "a.PDF",
		"https://arxiv.org/pdf/2501.17887":      "2501.17887.pdf",
		"https://example.com/":                  "article.pdf",
		"https://example.com":                   "article.pdf",
		"https://example.com/download?file=pdf": "download.pdf",
	} {
		assert.Equal(t, want, pdfName(address), address)
	}
}

func TestOnlyTheWorkerOfPDFJSCompilesWebAssembly(t *testing.T) {
	ts := setupTestServer(t)
	defer ts.cleanup()
	ts.addPdf(t)
	policy := func(path string) string {
		response := ts.get(t, "test-user", path)
		require.Equal(t, http.StatusOK, response.Code, path)
		return response.Header().Get("Content-Security-Policy")
	}
	assert.Contains(t, policy("/pdfjs/pdf.worker.min.mjs"), "script-src 'wasm-unsafe-eval'")
	page := policy("/articles/1")
	assert.Contains(t, page, "script-src 'self';")
	assert.Contains(t, page, "trusted-types pdf-worker")
	assert.NotContains(t, policy("/readlater"), "pdf-worker")
}
