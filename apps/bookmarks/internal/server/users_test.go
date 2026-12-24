package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// signedInUser is one user's browser.
type signedInUser struct {
	t      *testing.T
	server http.Handler
	cookie string
}

func (ts *TestServer) signIn(t *testing.T, subject string) signedInUser {
	t.Helper()
	userID, err := UserForSubject(ts.Store, subject)
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	require.NoError(t, ts.Sessions.StartSession(rec, httptest.NewRequest(http.MethodGet, "/", nil), userID))
	require.Len(t, rec.Result().Cookies(), 1)
	return signedInUser{t: t, server: ts.Server, cookie: rec.Result().Cookies()[0].String()}
}

func (user signedInUser) get(path string) string {
	user.t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Cookie", user.cookie)
	user.server.ServeHTTP(rec, req)
	require.Equal(user.t, http.StatusOK, rec.Code)
	return rec.Body.String()
}

func (user signedInUser) post(path string, form url.Values) {
	user.t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Cookie", user.cookie)
	user.server.ServeHTTP(rec, req)
	require.Equal(user.t, http.StatusFound, rec.Code)
}

func TestUsersBookmarkTheSameURLIndependently(t *testing.T) {
	ts := setupTestServer(t)
	defer ts.cleanup()
	alice, bob := ts.signIn(t, "alice"), ts.signIn(t, "bob")

	const link = "https://shared.example/page"
	editPage := "/addbookmark?url=" + url.QueryEscape(link)
	alice.post("/bookmarks", url.Values{"url": {link}, "title": {"Alice title"}, "description": {"Alice notes"}, "private": {"on"}})
	alicesPage := alice.get(editPage)
	require.Contains(t, alicesPage, "Alice notes")

	bob.post("/bookmarks", url.Values{"url": {link}, "title": {"Bob title"}})
	assert.Equal(t, alicesPage, alice.get(editPage), "Alice's bookmark must not change")
	assert.Contains(t, bob.get("/bookmarks"), "Bob title")
	assert.NotContains(t, bob.get("/bookmarks"), "Alice")

	// Saving it again changes the user's own bookmark instead of adding one.
	bob.post("/bookmarks", url.Values{"url": {link}, "title": {"Bob again"}})
	assert.NotContains(t, bob.get("/bookmarks"), "Bob title")
	assert.Contains(t, bob.get("/bookmarks?q=again"), link)
	assert.NotContains(t, alice.get("/bookmarks?q=again"), link)

	bob.post("/deletebookmark", url.Values{"url": {link}})
	assert.Equal(t, alicesPage, alice.get(editPage), "Alice's bookmark must survive")
}
