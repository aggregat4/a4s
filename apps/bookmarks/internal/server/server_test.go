package server

import (
	"fmt"
	"github.com/aggregat4/a4s/apps/bookmarks/internal/domain"
	"github.com/aggregat4/a4s/apps/bookmarks/internal/repository"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aggregat4/a4s/pkg/auth/session"
	"github.com/aggregat4/a4s/pkg/testing/oidcmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestServer represents a test server instance
type TestServer struct {
	Server     http.Handler
	Sessions   *session.Manager
	Store      *repository.Store
	Config     domain.Configuration
	TestUserID int
	DBPath     string
}

// setupTestServer creates a test server with in-memory database
func setupTestServer(t *testing.T) *TestServer {
	// Create temporary database file
	dbPath := filepath.Join(t.TempDir(), "test.db")

	// Initialize store
	store := &repository.Store{}
	err := store.InitAndVerifyDb(dbPath)
	require.NoError(t, err)

	// Create test configuration
	config := domain.Configuration{
		MaxContentDownloadAttempts:       3,
		MaxContentDownloadTimeoutSeconds: 30,
		MaxContentDownloadSizeBytes:      1024 * 1024,
		MaxBookmarksToDownload:           100,
		FeedCrawlingIntervalSeconds:      3600,
		MonthsToAddToFeed:                6,
		BookmarksPageSize:                10,
		DeliciousBookmarksBaseUrl:        "https://api.delicious.com",
	}

	// Create test user
	testUserID, err := store.FindOrCreateUser("test-user")
	require.NoError(t, err)

	controller := &Controller{
		Store:  store,
		Config: config,
	}

	idp, err := oidcmock.Run("bookmarks", "secret", "http://example.com/oidccallback", nil, "")
	require.NoError(t, err)
	t.Cleanup(idp.Close)
	sessions, err := session.NewManager(session.Config{
		IssuerURL:    idp.Issuer(),
		ClientID:     "bookmarks",
		ClientSecret: "secret",
		RedirectURL:  "http://example.com/oidccallback",
		SessionKey:   "test-session-key-of-at-least-32-characters",
		FallbackURL:  "/bookmarks",
	})
	require.NoError(t, err)

	return &TestServer{
		Server:     NewHandler(controller, sessions),
		Sessions:   sessions,
		Store:      store,
		Config:     config,
		TestUserID: testUserID,
		DBPath:     dbPath,
	}
}

// createTestSession logs the test user in and returns the Cookie header
// that carries the session.
func (ts *TestServer) createTestSession(t *testing.T) string {
	rec := httptest.NewRecorder()
	userID, err := UserForSubject(ts.Store, "test-user")
	require.NoError(t, err)
	require.Equal(t, fmt.Sprint(ts.TestUserID), userID)
	require.NoError(t, ts.Sessions.StartSession(rec, httptest.NewRequest(http.MethodGet, "/", nil), userID))
	cookies := rec.Result().Cookies()
	require.Len(t, cookies, 1)
	return cookies[0].String()
}

// addTestBookmarks adds sample bookmarks to the database
func (ts *TestServer) addTestBookmarks(t *testing.T) {
	bookmarks := []domain.Bookmark{
		{
			URL:         "https://example.com/article1",
			Title:       "Test Article 1",
			Description: "This is a test article about technology",
			Tags:        "tech,programming",
			Private:     false,
			Readlater:   false,
			Created:     time.Now().Add(-24 * time.Hour),
			Updated:     time.Now().Add(-24 * time.Hour),
		},
		{
			URL:         "https://example.com/article2",
			Title:       "Test Article 2",
			Description: "Another test article about science",
			Tags:        "science,research",
			Private:     true,
			Readlater:   true,
			Created:     time.Now().Add(-48 * time.Hour),
			Updated:     time.Now().Add(-48 * time.Hour),
		},
		{
			URL:         "https://example.com/article3",
			Title:       "Test Article 3",
			Description: "A third test article about programming",
			Tags:        "programming,golang",
			Private:     false,
			Readlater:   false,
			Created:     time.Now().Add(-72 * time.Hour),
			Updated:     time.Now().Add(-72 * time.Hour),
		},
	}

	err := ts.Store.SaveBookmarks(ts.TestUserID, bookmarks)
	require.NoError(t, err)
}

// cleanup cleans up test resources
func (ts *TestServer) cleanup() {
	if ts.Store != nil {
		ts.Store.Close()
	}
	if ts.DBPath != "" {
		os.Remove(ts.DBPath)
	}
}

func TestIntegration_BookmarksPage(t *testing.T) {
	ts := setupTestServer(t)
	defer ts.cleanup()

	// Add test bookmarks
	ts.addTestBookmarks(t)

	// Create request
	req := httptest.NewRequest(http.MethodGet, "/bookmarks", nil)
	rec := httptest.NewRecorder()

	// Create session
	sessionCookie := ts.createTestSession(t)
	req.Header.Set("Cookie", sessionCookie)

	// Execute request
	ts.Server.ServeHTTP(rec, req)

	// Assertions
	assert.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()
	assert.Contains(t, body, "Test Article 1<")
	assert.Contains(t, body, "Test Article 2<")
	assert.Contains(t, body, "Test Article 3<")
	assert.Contains(t, body, "https://example.com/article1")
	assert.Contains(t, body, "https://example.com/article2")
	assert.Contains(t, body, "https://example.com/article3")
	assert.Contains(t, body, `<div class="bookmark-url" title="https://example.com/article1">https://example.com/article1</div>`)
}

func TestIntegration_BookmarksPageWithSearch(t *testing.T) {
	ts := setupTestServer(t)
	defer ts.cleanup()

	// Add test bookmarks
	ts.addTestBookmarks(t)

	// Create request with search query
	req := httptest.NewRequest(http.MethodGet, "/bookmarks?q=programming", nil)
	rec := httptest.NewRecorder()

	// Create session
	sessionCookie := ts.createTestSession(t)
	req.Header.Set("Cookie", sessionCookie)

	// Execute request
	ts.Server.ServeHTTP(rec, req)

	// Assertions
	assert.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()
	assert.Contains(t, body, "Test Article 1<")    // Contains "programming" in tags
	assert.Contains(t, body, "Test Article 3<")    // Contains "programming" in tags
	assert.NotContains(t, body, "Test Article 2<") // Should not contain "science" article
}

func TestIntegration_AddBookmarkPage(t *testing.T) {
	ts := setupTestServer(t)
	defer ts.cleanup()

	// Create request
	req := httptest.NewRequest(http.MethodGet, "/addbookmark", nil)
	rec := httptest.NewRecorder()

	// Create session
	sessionCookie := ts.createTestSession(t)
	req.Header.Set("Cookie", sessionCookie)

	// Execute request
	ts.Server.ServeHTTP(rec, req)

	// Assertions
	assert.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()
	assert.Contains(t, body, "Add Bookmark")
}

func TestIntegration_AddBookmark(t *testing.T) {
	ts := setupTestServer(t)
	defer ts.cleanup()

	sessionCookie := ts.createTestSession(t)

	// Create POST request to add bookmark
	formData := url.Values{}
	formData.Set("url", "https://example.com/new-article")
	formData.Set("title", "New Test Article")
	formData.Set("description", "A new test article")
	formData.Set("tags", "test,new")
	formData.Set("private", "false")
	formData.Set("readlater", "on") // HTML checkbox sends "on" when checked

	req := httptest.NewRequest(http.MethodPost, "/bookmarks", strings.NewReader(formData.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "http://example.com")
	req.Header.Set("Cookie", sessionCookie)
	rec := httptest.NewRecorder()

	// Execute request
	ts.Server.ServeHTTP(rec, req)

	// Assertions
	assert.Equal(t, http.StatusFound, rec.Code) // Should redirect

	// Verify bookmark was added to database
	bookmark, err := ts.Store.FindExistingBookmark("https://example.com/new-article", ts.TestUserID)
	require.NoError(t, err)
	assert.Equal(t, "New Test Article", bookmark.Title)
	assert.Equal(t, "A new test article", bookmark.Description)
	assert.Equal(t, "test,new", bookmark.Tags)
	assert.False(t, bookmark.Private)
	assert.True(t, bookmark.Readlater)
}

func TestIntegration_DeleteBookmark(t *testing.T) {
	ts := setupTestServer(t)
	defer ts.cleanup()

	// Add test bookmarks
	ts.addTestBookmarks(t)

	sessionCookie := ts.createTestSession(t)

	// Verify bookmark exists before deletion
	_, err := ts.Store.FindExistingBookmarkId("https://example.com/article1", ts.TestUserID)
	require.NoError(t, err)

	// Create POST request to delete bookmark
	formData := url.Values{}
	formData.Set("url", "https://example.com/article1") // Delete endpoint expects URL, not bookmark_id

	req := httptest.NewRequest(http.MethodPost, "/deletebookmark", strings.NewReader(formData.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "http://example.com")
	req.Header.Set("Cookie", sessionCookie)
	rec := httptest.NewRecorder()

	// Execute request
	ts.Server.ServeHTTP(rec, req)

	// Assertions
	assert.Equal(t, http.StatusFound, rec.Code) // Should redirect

	// Verify bookmark was deleted from database
	_, err = ts.Store.FindExistingBookmarkId("https://example.com/article1", ts.TestUserID)
	assert.Error(t, err) // Should not find the bookmark
}

func TestIntegration_RSSFeed(t *testing.T) {
	ts := setupTestServer(t)
	defer ts.cleanup()

	// Add test bookmarks with readlater flag
	bookmarks := []domain.Bookmark{
		{
			URL:         "https://example.com/article1",
			Title:       "Test Article 1",
			Description: "This is a test article about technology",
			Tags:        "tech,programming",
			Private:     false,
			Readlater:   true, // Mark as read later
			Created:     time.Now().Add(-24 * time.Hour),
			Updated:     time.Now().Add(-24 * time.Hour),
		},
		{
			URL:         "https://example.com/article2",
			Title:       "Test Article 2",
			Description: "Another test article about science",
			Tags:        "science,research",
			Private:     true,
			Readlater:   true, // Mark as read later
			Created:     time.Now().Add(-48 * time.Hour),
			Updated:     time.Now().Add(-48 * time.Hour),
		},
	}

	for _, bookmark := range bookmarks {
		require.NoError(t, ts.Store.AddOrUpdateBookmark(bookmark, ts.TestUserID))
	}

	// Get bookmark IDs and add them to read_later table with content
	bookmark1ID, err := ts.Store.FindExistingBookmarkId("https://example.com/article1", ts.TestUserID)
	require.NoError(t, err)

	bookmark2ID, err := ts.Store.FindExistingBookmarkId("https://example.com/article2", ts.TestUserID)
	require.NoError(t, err)

	// Add entries to read_later table with content
	// First save feed candidates
	err = ts.Store.SaveFeedCandidate(domain.FeedCandidate{BookmarkId: int(bookmark1ID), UserId: ts.TestUserID})
	require.NoError(t, err)
	err = ts.Store.SaveFeedCandidate(domain.FeedCandidate{BookmarkId: int(bookmark2ID), UserId: ts.TestUserID})
	require.NoError(t, err)

	// Then update with content (this would normally be done by the crawler)
	// For testing, we'll use the SaveBookmarkContent method
	content1 := domain.ReadLaterBookmarkWithContent{
		Url:                   "https://example.com/article1",
		SuccessfullyRetrieved: true,
		Title:                 "Test Article 1",
		Byline:                "Test Author",
		Content:               "<html><body>Test content 1</body></html>",
		RetrievalTime:         time.Now(),
		ContentType:           "text/html",
	}

	content2 := domain.ReadLaterBookmarkWithContent{
		Url:                   "https://example.com/article2",
		SuccessfullyRetrieved: true,
		Title:                 "Test Article 2",
		Byline:                "Test Author",
		Content:               "<html><body>Test content 2</body></html>",
		RetrievalTime:         time.Now(),
		ContentType:           "text/html",
	}

	// Get the read_later IDs (they should be 1 and 2 since we just inserted them)
	err = ts.Store.SaveBookmarkContent(1, content1, content1.Content, 1)
	require.NoError(t, err)
	err = ts.Store.SaveBookmarkContent(2, content2, content2.Content, 1)
	require.NoError(t, err)

	// Get feed ID for user
	feedID, err := ts.Store.GetOrCreateFeedIdForUser(ts.TestUserID)
	require.NoError(t, err)

	// Create request
	req := httptest.NewRequest(http.MethodGet, "/feeds/"+feedID, nil)
	rec := httptest.NewRecorder()

	// Execute request
	ts.Server.ServeHTTP(rec, req)

	// Assertions
	assert.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()
	assert.Contains(t, body, "<?xml")
	assert.Contains(t, body, "<rss")
	assert.Contains(t, body, "Test Article 1")
	assert.Contains(t, body, "Test Article 2")
	assert.Contains(t, body, "https://example.com/article1")
	assert.Contains(t, body, "https://example.com/article2")
}

// Once downloaded, an article has another id, so readers would show it twice.
func TestTheFeedLeavesOutArticlesThatAreNotDownloadedYet(t *testing.T) {
	ts := setupTestServer(t)
	defer ts.cleanup()
	require.NoError(t, ts.Store.AddOrUpdateBookmark(domain.Bookmark{URL: "https://example.com/article", Title: "An article", Readlater: true}, ts.TestUserID))
	candidates, err := ts.Store.FindFeedCandidates()
	require.NoError(t, err)
	require.Len(t, candidates, 1)
	require.NoError(t, ts.Store.SaveFeedCandidate(candidates[0]))

	assert.NotContains(t, ts.feed(t), "<item>")

	waiting, err := ts.Store.GetBookmarksToDownload(3, 10)
	require.NoError(t, err)
	require.Len(t, waiting, 1)
	require.NoError(t, ts.Store.SaveBookmarkContent(waiting[0].Id, domain.ReadLaterBookmarkWithContent{Title: "An article", RetrievalTime: time.Unix(1, 0)}, "", 1))
	assert.Contains(t, ts.feed(t), "<item>", "a page without readable content is still listed")
}

// save submits the form that adds or edits a bookmark.
func (ts *TestServer) save(t *testing.T, address string, readLater bool) {
	t.Helper()
	form := url.Values{"url": {address}, "title": {address}}
	if readLater {
		form.Set("readlater", "on")
	}
	require.Equal(t, http.StatusFound, ts.post(t, "/bookmarks", form).Code)
}

func (ts *TestServer) post(t *testing.T, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Cookie", ts.createTestSession(t))
	rec := httptest.NewRecorder()
	ts.Server.ServeHTTP(rec, req)
	return rec
}

func (ts *TestServer) feed(t *testing.T) string {
	t.Helper()
	feedID, err := ts.Store.GetOrCreateFeedIdForUser(ts.TestUserID)
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	ts.Server.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/feeds/"+feedID, nil))
	require.Equal(t, http.StatusOK, rec.Code)
	return rec.Body.String()
}

// download gives every article that waits for it this content.
func (ts *TestServer) download(t *testing.T, content string) {
	t.Helper()
	candidates, err := ts.Store.FindFeedCandidates()
	require.NoError(t, err)
	for _, candidate := range candidates {
		require.NoError(t, ts.Store.SaveFeedCandidate(candidate))
	}
	waiting, err := ts.Store.GetBookmarksToDownload(3, 100)
	require.NoError(t, err)
	for _, article := range waiting {
		require.NoError(t, ts.Store.SaveBookmarkContent(article.Id,
			domain.ReadLaterBookmarkWithContent{Title: article.Url, RetrievalTime: time.Now(), ContentType: "text/html"}, content, 1))
	}
}

func TestTheFeedFollowsReadLater(t *testing.T) {
	ts := setupTestServer(t)
	defer ts.cleanup()
	const address = "https://example.com/article"
	ts.save(t, address, true)
	ts.download(t, "<p>Text</p>")
	require.Contains(t, ts.feed(t), address)

	ts.save(t, address, false)
	assert.NotContains(t, ts.feed(t), address)

	ts.save(t, address, true)
	assert.Contains(t, ts.feed(t), address, "the text is still there")
}

func TestIntegration_Pagination(t *testing.T) {
	ts := setupTestServer(t)
	defer ts.cleanup()

	// Add more bookmarks than page size
	bookmarks := make([]domain.Bookmark, 15)
	for i := 0; i < 15; i++ {
		bookmarks[i] = domain.Bookmark{
			URL:         fmt.Sprintf("https://example.com/article%d", i+1),
			Title:       fmt.Sprintf("Test Article %d", i+1),
			Description: fmt.Sprintf("Description for article %d", i+1),
			Tags:        "test",
			Private:     false,
			Readlater:   false,
			Created:     time.Now().Add(-time.Duration(i) * time.Hour),
			Updated:     time.Now().Add(-time.Duration(i) * time.Hour),
		}
	}

	err := ts.Store.SaveBookmarks(ts.TestUserID, bookmarks)
	require.NoError(t, err)

	// Test first page
	req := httptest.NewRequest(http.MethodGet, "/bookmarks", nil)
	rec := httptest.NewRecorder()

	sessionCookie := ts.createTestSession(t)
	req.Header.Set("Cookie", sessionCookie)

	ts.Server.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)

	body := rec.Body.String()
	// Should show first 10 bookmarks (page size)
	assert.Contains(t, body, "Test Article 1")
	assert.Contains(t, body, "Test Article 10")
	assert.NotContains(t, body, "Test Article 11") // Should not be on first page

	// Test that pagination links exist in the response
	assert.Contains(t, body, "Previous")
	assert.Contains(t, body, "Next")

	// Test pagination to next page using a known offset
	// Since we have 15 bookmarks and page size is 10, the offset should be the timestamp of the 10th bookmark
	// We'll use the timestamp of the 10th bookmark (which should be 10 hours ago)
	offset := time.Now().Add(-10 * time.Hour).Unix()

	req = httptest.NewRequest(http.MethodGet, fmt.Sprintf("/bookmarks?direction=1&offset=%d", offset), nil)
	rec = httptest.NewRecorder()
	req.Header.Set("Cookie", sessionCookie)

	ts.Server.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)

	body = rec.Body.String()
	// Should show next page of bookmarks (articles 12-15)
	assert.Contains(t, body, "Test Article 12<")
	assert.Contains(t, body, "Test Article 15<")
	// Verify that articles from the first page are not on the second page
	assert.NotContains(t, body, "Test Article 1<")
	assert.NotContains(t, body, "Test Article 5<")
	assert.NotContains(t, body, "Test Article 10<")
}

func TestIntegration_UnauthorizedAccess(t *testing.T) {
	ts := setupTestServer(t)
	defer ts.cleanup()

	// Test accessing bookmarks without session
	req := httptest.NewRequest(http.MethodGet, "/bookmarks", nil)
	rec := httptest.NewRecorder()

	ts.Server.ServeHTTP(rec, req)

	// Without login the request goes to the OpenID Provider instead.
	assert.Equal(t, http.StatusFound, rec.Code)
	location, err := url.Parse(rec.Header().Get("Location"))
	require.NoError(t, err)
	assert.Equal(t, "/auth", location.Path)
}

func TestIntegration_BookmarkSearchHighlighting(t *testing.T) {
	ts := setupTestServer(t)
	defer ts.cleanup()

	// Add bookmarks with specific content for search highlighting
	bookmarks := []domain.Bookmark{
		{
			URL:         "https://example.com/golang-article",
			Title:       "Golang Programming Guide",
			Description: "Learn Golang programming language",
			Tags:        "golang,programming",
			Private:     false,
			Readlater:   false,
			Created:     time.Now().Add(-24 * time.Hour),
			Updated:     time.Now().Add(-24 * time.Hour),
		},
	}

	err := ts.Store.SaveBookmarks(ts.TestUserID, bookmarks)
	require.NoError(t, err)

	// Search for "golang"
	req := httptest.NewRequest(http.MethodGet, "/bookmarks?q=golang", nil)
	rec := httptest.NewRecorder()

	sessionCookie := ts.createTestSession(t)
	req.Header.Set("Cookie", sessionCookie)

	ts.Server.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)

	body := rec.Body.String()
	// Should contain highlighted search terms
	assert.Contains(t, body, "<mark>golang</mark>")
}

// Test the highlight function (keeping the original test)
func TestHighlight(t *testing.T) {
	// Test that the function correctly replaces "{{mark}}" and "{{endmark}}" with HTML <mark> tags
	input := "{{mark}}Hello, world!{{endmark}}"
	expected := "<mark>Hello, world!</mark>"
	if output := highlight(input); output != expected {
		t.Errorf("highlight(%q) returned %q, expected %q", input, output, expected)
	}

	// Test that the function correctly handles input that does not contain "{{mark}}" and "{{endmark}}"
	input = "Hello, world!"
	expected = "Hello, world!"
	if output := highlight(input); output != expected {
		t.Errorf("highlight(%q) returned %q, expected %q", input, output, expected)
	}

	// Test that the function correctly handles input that contains "{{mark}}" and "{{endmark}}" with no text in between
	input = "{{mark}}{{endmark}}"
	expected = "<mark></mark>"
	if output := highlight(input); output != expected {
		t.Errorf("highlight(%q) returned %q, expected %q", input, output, expected)
	}
}
