package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSearchTakesAnyText(t *testing.T) {
	ts := setupTestServer(t)
	defer ts.cleanup()
	user := ts.signIn(t, "somebody")
	for link, title := range map[string]string{
		"https://one.example.com/":   "Learning c++ the hard way",
		"https://two.example.org/":   "A foo-bar primer",
		"https://three.example.net/": `Rock & roll, "live" and loud`,
	} {
		user.post("/bookmarks", url.Values{"url": {link}, "title": {title}})
	}

	const one, two, three = "https://one.example.com/", "https://two.example.org/", "https://three.example.net/"
	for query, want := range map[string][]string{
		"c++":              {one},
		"c++ hard":         {one},
		"c ++":             {one},
		"foo-bar":          {two},
		"one.example.com":  {one},
		one:                {one},
		"primer: foo":      {two},
		"rock & roll":      {three},
		`"live`:            {three},
		"roll's":           nil,
		"(":                nil,
		"++":               nil,
		"*":                nil,
		"foo-\x00bar":      {two},
		"c++ primer":       nil,   // every word has to match
		"prim*":            {two}, // SQLite's query syntax keeps working
		`"hard way"`:       {one},
		`"way hard"`:       nil,
		"primer OR hard":   {one, two},
		"title:primer":     {two},
		"example NOT hard": {two, three},
	} {
		// The search form shows the query as well, so look for the bookmarks'
		// own elements.
		page := user.get("/bookmarks?" + url.Values{"q": {query}}.Encode())
		for _, link := range []string{one, two, three} {
			shown := `<div class="bookmark-url" title="` + link + `">`
			if slices.Contains(want, link) {
				assert.Contains(t, page, shown, "query %q", query)
			} else {
				assert.NotContains(t, page, shown, "query %q", query)
			}
		}
	}
}

// revisit loads a page like a browser that has a copy of it: it returns the
// status, and the validators to send the next time.
func (user signedInUser) revisit(path string, validators http.Header) (int, http.Header) {
	user.t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Cookie", user.cookie)
	if etag := validators.Get("ETag"); etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	if modified := validators.Get("Last-Modified"); modified != "" {
		req.Header.Set("If-Modified-Since", modified)
	}
	rec := httptest.NewRecorder()
	user.server.ServeHTTP(rec, req)
	return rec.Code, rec.Result().Header
}

func TestBrowserSeesEveryChange(t *testing.T) {
	ts := setupTestServer(t)
	defer ts.cleanup()
	user := ts.signIn(t, "somebody")
	const link = "https://example.com/page"

	_, empty := user.revisit("/bookmarks", nil)
	user.post("/bookmarks", url.Values{"url": {link}, "title": {"First"}})
	status, first := user.revisit("/bookmarks", empty)
	require.Equal(t, http.StatusOK, status)

	status, _ = user.revisit("/bookmarks", first)
	assert.Equal(t, http.StatusNotModified, status, "nothing changed")

	// All of this happens within a second.
	user.post("/bookmarks", url.Values{"url": {link}, "title": {"Second"}})
	status, second := user.revisit("/bookmarks", first)
	assert.Equal(t, http.StatusOK, status, "the title changed")

	user.post("/deletebookmark", url.Values{"url": {link}})
	status, _ = user.revisit("/bookmarks", second)
	assert.Equal(t, http.StatusOK, status, "the bookmark was deleted")

	other := ts.signIn(t, "somebody else")
	user.post("/bookmarks", url.Values{"url": {link}, "title": {"Second"}})
	other.post("/bookmarks", url.Values{"url": {link + "/other"}, "title": {"Other"}})
	_, mine := user.revisit("/bookmarks", nil)
	status, _ = other.revisit("/bookmarks", mine)
	assert.Equal(t, http.StatusOK, status, "another user signed in with the same browser")
}
