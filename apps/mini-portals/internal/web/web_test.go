package web

import (
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
	"github.com/aggregat4/a4s/pkg/auth/session"
	"github.com/aggregat4/a4s/pkg/testing/oidcmock"
)

// The clock of every test: pages do not depend on when the tests run.
var testNow = time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)

func openStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(":memory:", func() time.Time { return testNow })
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// testPortal is a running portal and a browser-like client for it, which keeps
// cookies and does not follow redirects unless asked to.
type testPortal struct {
	t      *testing.T
	url    string
	store  *store.Store
	client *http.Client
}

func newPortal(t *testing.T, db *store.Store, cfg Config) *testPortal {
	t.Helper()
	cfg.Store = db
	if cfg.Title == "" {
		cfg.Title = "Tadao Ando"
	}
	var handler http.Handler
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	if cfg.BaseURL == "" {
		cfg.BaseURL = server.URL
	}
	var err error
	handler, err = NewHandler(cfg)
	require.NoError(t, err)
	jar, err := cookiejar.New(nil)
	require.NoError(t, err)
	return &testPortal{t: t, url: server.URL, store: db, client: &http.Client{
		Jar: jar,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}
}

// newDevPortal runs a portal in dev mode. The client is the dev user, a
// curator, unless it sets the dev user cookie to someone else.
func newDevPortal(t *testing.T) *testPortal {
	return newPortal(t, openStore(t), Config{DevUser: "curator"})
}

func (p *testPortal) setDevUser(user string) {
	u, err := url.Parse(p.url)
	require.NoError(p.t, err)
	p.client.Jar.SetCookies(u, []*http.Cookie{{Name: session.DevUserCookie, Value: user}})
}

type response struct {
	status   int
	location string
	body     string
	header   http.Header
}

func (p *testPortal) do(req *http.Request) response {
	p.t.Helper()
	res, err := p.client.Do(req)
	require.NoError(p.t, err)
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	require.NoError(p.t, err)
	return response{status: res.StatusCode, location: res.Header.Get("Location"), body: string(body), header: res.Header}
}

func (p *testPortal) get(path string) response {
	p.t.Helper()
	req, err := http.NewRequest(http.MethodGet, p.url+path, nil)
	require.NoError(p.t, err)
	return p.do(req)
}

// post sends a form as a browser does from one of the portal's own pages.
func (p *testPortal) post(path string, form url.Values) response {
	p.t.Helper()
	return p.postFrom(path, form, "same-origin")
}

func (p *testPortal) postFrom(path string, form url.Values, fetchSite string) response {
	p.t.Helper()
	req, err := http.NewRequest(http.MethodPost, p.url+path, strings.NewReader(form.Encode()))
	require.NoError(p.t, err)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", fetchSite)
	return p.do(req)
}

// follow requests a page and follows its redirects, as a browser does.
func (p *testPortal) follow(path string) response {
	p.t.Helper()
	target := p.url + path
	for range 10 {
		req, err := http.NewRequest(http.MethodGet, target, nil)
		require.NoError(p.t, err)
		res := p.do(req)
		if res.location == "" {
			return res
		}
		next, err := url.Parse(res.location)
		require.NoError(p.t, err)
		base, err := url.Parse(target)
		require.NoError(p.t, err)
		target = base.ResolveReference(next).String()
	}
	p.t.Fatal("too many redirects")
	return response{}
}

func (p *testPortal) createEntry(title string, year int) int64 {
	p.t.Helper()
	id, err := p.store.CreateEntry(context.Background(), store.EntryInput{Title: title, Slug: slugify(title), Year: year, Type: "building"})
	require.NoError(p.t, err)
	return id
}

func itoa(id int64) string { return strconv.FormatInt(id, 10) }

// The first-implementation loop of the spec: a curator signs in through the
// OpenID Provider, adds a link proposal by hand, edits its annotation and
// approves it, and the link appears on the public page, on /recent and in
// the feed.
func TestCuratorSignsInAndPublishesAProposedLink(t *testing.T) {
	db := openStore(t)
	idp, err := oidcmock.Run("mini-portals", "secret", "", nil, "")
	require.NoError(t, err)
	t.Cleanup(idp.Close)

	var handler http.Handler
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	idp.SetRedirectURI(server.URL + "/auth/callback")
	sessions, err := session.NewManager(session.Config{
		IssuerURL:    idp.Issuer(),
		ClientID:     "mini-portals",
		ClientSecret: "secret",
		RedirectURL:  server.URL + "/auth/callback",
		SessionKey:   "test-session-key-of-at-least-32-characters",
		FallbackURL:  "/curate",
	})
	require.NoError(t, err)
	handler, err = NewHandler(Config{Store: db, Title: "Tadao Ando", BaseURL: "https://ando.example.org", Auth: sessions, Curators: []string{"mock-user"}})
	require.NoError(t, err)
	jar, err := cookiejar.New(nil)
	require.NoError(t, err)
	p := &testPortal{t: t, url: server.URL, store: db, client: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}}

	church := p.createEntry("Church of the Light", 1989)

	// Public pages need no sign-in; the curator UI sends you to sign in.
	assert.Equal(t, http.StatusOK, p.get("/").status)
	signIn := p.get("/curate")
	require.Equal(t, http.StatusFound, signIn.status)
	assert.True(t, strings.HasPrefix(signIn.location, idp.Issuer()+"/auth"), signIn.location)

	inbox := p.follow("/curate")
	require.Equal(t, http.StatusOK, inbox.status)
	assert.Contains(t, inbox.body, "No proposals wait for review.")
	assert.Contains(t, inbox.body, `<form method="post" action="/auth/logout">`)

	res := p.post("/curate/proposals", url.Values{
		"url":        {"https://example.org/essays/light"},
		"title":      {"On the Church of the Light"},
		"excerpt":    {"The cross is cut into the concrete wall."},
		"entry":      {itoa(church)},
		"annotation": {"A first draft."},
	})
	require.Equal(t, http.StatusSeeOther, res.status, res.body)

	inbox = p.get("/curate")
	assert.Contains(t, inbox.body, "On the Church of the Light")
	assert.Contains(t, inbox.body, "The cross is cut into the concrete wall.")
	assert.Contains(t, inbox.body, "Inbox (1)")
	proposals, err := db.PendingProposals(context.Background())
	require.NoError(t, err)
	require.Len(t, proposals, 1)

	// Nothing is public before approval.
	entryPage := p.follow("/works/" + itoa(church))
	assert.NotContains(t, entryPage.body, "example.org/essays/light")

	res = p.post("/curate/proposals/"+itoa(proposals[0].ID)+"/approve", url.Values{
		"entry":      {itoa(church)},
		"url":        {"https://example.org/essays/light"},
		"title":      {"On the Church of the Light"},
		"annotation": {"How a cross of daylight makes the room."},
	})
	require.Equal(t, http.StatusSeeOther, res.status, res.body)
	assert.Contains(t, p.get("/curate").body, "No proposals wait for review.")

	entryPage = p.follow("/works/" + itoa(church))
	require.Equal(t, http.StatusOK, entryPage.status)
	assert.Contains(t, entryPage.body, `href="https://example.org/essays/light"`)
	assert.Contains(t, entryPage.body, "How a cross of daylight makes the room.")
	assert.NotContains(t, entryPage.body, "A first draft.")

	recent := p.get("/recent")
	assert.Contains(t, recent.body, "On the Church of the Light</a>, added to")
	assert.Contains(t, recent.body, "19 December 2026")

	feed := p.get("/feed.xml")
	assert.Equal(t, "application/atom+xml; charset=utf-8", feed.header.Get("Content-Type"))
	assert.Contains(t, feed.body, "<title>On the Church of the Light</title>")
	assert.Contains(t, feed.body, `href="https://example.org/essays/light"`)
	assert.Contains(t, feed.body, "https://ando.example.org/works/"+itoa(church)+"/church-of-the-light")

	// A reviewed source is not proposed again.
	res = p.post("/curate/proposals", url.Values{"url": {"https://example.org/essays/light"}})
	assert.Equal(t, http.StatusBadRequest, res.status)
	assert.Contains(t, res.body, "This source was already reviewed")

	// Signing out ends the session: the curator UI asks to sign in again.
	res = p.post("/auth/logout", url.Values{})
	require.Equal(t, http.StatusFound, res.status)
	signIn = p.get("/curate")
	require.Equal(t, http.StatusFound, signIn.status)
	assert.True(t, strings.HasPrefix(signIn.location, idp.Issuer()+"/auth"), signIn.location)
}

func TestEveryResponseHasSecurityHeaders(t *testing.T) {
	p := newDevPortal(t)
	for _, path := range []string{"/", "/curate", "/no-such-page", "/static/public.css", "/healthz"} {
		res := p.get(path)
		assert.Contains(t, res.header.Get("Content-Security-Policy"), "script-src 'none'", path)
		assert.Equal(t, "nosniff", res.header.Get("X-Content-Type-Options"), path)
		assert.Equal(t, "same-origin", res.header.Get("Referrer-Policy"), path)
	}
}

func TestHealthAndVersion(t *testing.T) {
	p := newPortal(t, openStore(t), Config{Version: "v1.2.3"})
	res := p.get("/healthz")
	assert.Equal(t, http.StatusOK, res.status)
	assert.Equal(t, "ok\n", res.body)
	assert.Equal(t, "no-store", res.header.Get("Cache-Control"))
	res = p.get("/version")
	assert.JSONEq(t, `{"version": "v1.2.3"}`, res.body)
}

func TestAssetsAreRevalidatedWithETags(t *testing.T) {
	p := newDevPortal(t)
	for _, path := range []string{"/static/public.css", "/shared/tokens.css", "/theme/theme.css"} {
		res := p.get(path)
		require.Equal(t, http.StatusOK, res.status, path)
		assert.Equal(t, "no-cache", res.header.Get("Cache-Control"), path)
		assert.Equal(t, "text/css; charset=utf-8", res.header.Get("Content-Type"), path)
		etag := res.header.Get("ETag")
		require.NotEmpty(t, etag, path)

		req, err := http.NewRequest(http.MethodGet, p.url+path, nil)
		require.NoError(t, err)
		req.Header.Set("If-None-Match", etag)
		assert.Equal(t, http.StatusNotModified, p.do(req).status, path)
	}
	assert.Equal(t, http.StatusNotFound, p.get("/static/missing.css").status)
}

func TestPublicAndCuratorPagesHaveAnIcon(t *testing.T) {
	p := newDevPortal(t)
	for _, path := range []string{"/", "/curate"} {
		assert.Contains(t, p.get(path).body, `<link rel="icon" type="image/svg+xml" href="/static/favicon.svg">`, path)
	}
	res := p.get("/static/favicon.svg")
	assert.Equal(t, http.StatusOK, res.status)
	assert.Equal(t, "image/svg+xml", res.header.Get("Content-Type"))
}

func TestPhonesFindAnIconForTheHomeScreen(t *testing.T) {
	p := newDevPortal(t)
	for _, path := range []string{"/", "/curate"} {
		page := p.get(path).body
		assert.Contains(t, page, `<link rel="apple-touch-icon" href="/static/apple-touch-icon.png">`, path)
		assert.Contains(t, page, `<link rel="manifest" href="/manifest.json">`, path)
	}
	assert.Equal(t, "image/png", p.get("/static/apple-touch-icon.png").header.Get("Content-Type"))

	res := p.get("/manifest.json")
	assert.Equal(t, "application/json", res.header.Get("Content-Type"))
	var manifest struct {
		Name  string
		Icons []struct{ Src, Sizes string }
	}
	require.NoError(t, json.Unmarshal([]byte(res.body), &manifest))
	assert.Equal(t, "Tadao Ando", manifest.Name)
	require.Len(t, manifest.Icons, 2)
	for _, icon := range manifest.Icons {
		config, err := png.DecodeConfig(strings.NewReader(p.get(icon.Src).body))
		require.NoError(t, err, icon.Src)
		assert.Equal(t, icon.Sizes, fmt.Sprintf("%dx%d", config.Width, config.Height))
	}
}

func TestOnlyCuratorsMayCurate(t *testing.T) {
	p := newDevPortal(t)
	p.setDevUser("reader")

	res := p.get("/curate")
	assert.Equal(t, http.StatusForbidden, res.status)
	assert.Contains(t, res.body, "Curators only")
	res = p.post("/curate/entries", url.Values{"title": {"Azuma House"}})
	assert.Equal(t, http.StatusForbidden, res.status)
	entries, err := p.store.Entries(context.Background())
	require.NoError(t, err)
	assert.Empty(t, entries)

	assert.Equal(t, http.StatusOK, p.get("/").status)
	assert.Equal(t, http.StatusOK, p.get("/recent").status)
}

func TestCrossSitePostsAreRejected(t *testing.T) {
	p := newDevPortal(t)

	res := p.postFrom("/curate/entries", url.Values{"title": {"Azuma House"}}, "cross-site")
	assert.Equal(t, http.StatusForbidden, res.status)
	entries, err := p.store.Entries(context.Background())
	require.NoError(t, err)
	assert.Empty(t, entries)

	res = p.postFrom("/curate/entries", url.Values{"title": {"Azuma House"}}, "same-origin")
	assert.Equal(t, http.StatusSeeOther, res.status)
	entries, err = p.store.Entries(context.Background())
	require.NoError(t, err)
	assert.Len(t, entries, 1)
}

func TestRejectedProposalsStayPrivate(t *testing.T) {
	p := newDevPortal(t)
	church := p.createEntry("Church of the Light", 1989)
	id, err := p.store.CreateProposal(context.Background(), store.ProposalInput{
		EntryID: church, URL: "https://example.org/spam", SourceURL: "https://example.org/spam", MadeBy: "curator",
	})
	require.NoError(t, err)

	res := p.post("/curate/proposals/"+itoa(id)+"/reject", url.Values{})
	require.Equal(t, http.StatusSeeOther, res.status, res.body)

	assert.NotContains(t, p.follow("/works/"+itoa(church)).body, "example.org/spam")
	assert.NotContains(t, p.get("/recent").body, "example.org/spam")
	res = p.post("/curate/proposals/"+itoa(id)+"/reject", url.Values{})
	assert.Equal(t, http.StatusBadRequest, res.status)
	assert.Contains(t, res.body, "already reviewed")
}

func TestApprovingNeedsAnEntry(t *testing.T) {
	p := newDevPortal(t)
	id, err := p.store.CreateProposal(context.Background(), store.ProposalInput{
		URL: "https://example.org/a", SourceURL: "https://example.org/a", MadeBy: "curator",
	})
	require.NoError(t, err)

	res := p.post("/curate/proposals/"+itoa(id)+"/approve", url.Values{"url": {"https://example.org/a"}})
	assert.Equal(t, http.StatusBadRequest, res.status)
	assert.Contains(t, res.body, "Choose the entry the link belongs to.")
	pending, err := p.store.PendingProposals(context.Background())
	require.NoError(t, err)
	assert.Len(t, pending, 1)
}

func TestALinkNoEntryFitsStartsANewEntry(t *testing.T) {
	p := newDevPortal(t)
	ctx := context.Background()
	p.createEntry("Church of the Light", 1989)
	page := "https://example.org/4x4"
	id, err := p.store.CreateProposal(ctx, store.ProposalInput{
		URL: page, SourceURL: page, Title: "4×4の家 写真一覧", MadeBy: "curator",
	})
	require.NoError(t, err)

	// The card offers a new entry, named after the page to start with.
	inbox := p.get("/curate").body
	assert.Contains(t, inbox, "No entry fits? Approve it for a new entry")
	assert.Contains(t, inbox, `name="entry_title" value="4×4の家 写真一覧"`)

	form := url.Values{"url": {page}, "title": {"4×4の家 写真一覧"}, "annotation": {"Photos and plans."}}
	res := p.post("/curate/proposals/"+itoa(id)+"/new-entry", form)
	assert.Equal(t, http.StatusBadRequest, res.status)
	assert.Contains(t, res.body, "The new entry needs a title.")

	form.Set("entry_title", "4×4 House")
	form.Set("entry_type", "House")
	form.Set("entry_year", "2003")
	res = p.post("/curate/proposals/"+itoa(id)+"/new-entry", form)
	require.Equal(t, http.StatusSeeOther, res.status, res.body)
	entry, err := strconv.ParseInt(strings.TrimPrefix(res.header.Get("Location"), "/curate/entries/"), 10, 64)
	require.NoError(t, err)

	public := p.follow("/works/" + itoa(entry)).body
	assert.Contains(t, public, "4×4 House")
	assert.Contains(t, public, page)
	assert.Contains(t, public, "Photos and plans.")
	pending, err := p.store.PendingProposals(ctx)
	require.NoError(t, err)
	assert.Empty(t, pending)
	res = p.post("/curate/proposals/"+itoa(id)+"/new-entry", form)
	assert.Equal(t, http.StatusBadRequest, res.status)
	assert.Contains(t, res.body, "already reviewed")
	entries, err := p.store.Entries(ctx)
	require.NoError(t, err)
	assert.Len(t, entries, 2, "no entry is added for a proposal already reviewed")
}

func TestIndexGroupsEntriesByYear(t *testing.T) {
	p := newDevPortal(t)
	p.createEntry("Water Temple", 1991)
	p.createEntry("Row House in Sumiyoshi", 1976)
	p.createEntry("Church of the Light", 1989)
	p.createEntry("Unbuilt Tower", 0)

	body := p.get("/").body
	order := []string{"1976", "Row House in Sumiyoshi", "1989", "Church of the Light", "1991", "Water Temple", "Undated", "Unbuilt Tower"}
	last := -1
	for _, s := range order {
		i := strings.Index(body, s)
		require.Greater(t, i, last, "%q out of order", s)
		last = i
	}
}

func TestEntryAddressesFollowTheSlug(t *testing.T) {
	p := newDevPortal(t)
	res := p.post("/curate/entries", url.Values{"title": {"Église de la Lumière"}, "year": {"1989"}})
	require.Equal(t, http.StatusSeeOther, res.status, res.body)
	entries, err := p.store.Entries(context.Background())
	require.NoError(t, err)
	require.Len(t, entries, 1)
	id := itoa(entries[0].ID)
	assert.Equal(t, "eglise-de-la-lumiere", entries[0].Slug)

	res = p.get("/works/" + id)
	assert.Equal(t, http.StatusMovedPermanently, res.status)
	assert.Equal(t, "/works/"+id+"/eglise-de-la-lumiere", res.location)

	res = p.post("/curate/entries/"+id, url.Values{"title": {"Church of the Light"}, "slug": {"church-of-the-light"}, "year": {"1989"}})
	require.Equal(t, http.StatusSeeOther, res.status, res.body)
	res = p.get("/works/" + id + "/eglise-de-la-lumiere")
	assert.Equal(t, http.StatusMovedPermanently, res.status)
	assert.Equal(t, "/works/"+id+"/church-of-the-light", res.location)
	assert.Equal(t, http.StatusOK, p.get("/works/"+id+"/church-of-the-light").status)

	res = p.post("/curate/entries/"+id, url.Values{"title": {"Church of the Light"}, "slug": {"Not A Slug"}})
	assert.Equal(t, http.StatusBadRequest, res.status)
	assert.Contains(t, res.body, "not-a-slug")
	assert.Contains(t, res.body, `value="Not A Slug"`)

	assert.Equal(t, http.StatusNotFound, p.get("/works/999/x").status)
	assert.Equal(t, http.StatusNotFound, p.get("/no-such-page").status)
}

func TestPostsAreSanitizedMarkdown(t *testing.T) {
	p := newDevPortal(t)
	id := p.createEntry("Church of the Light", 1989)
	res := p.post("/curate/entries/"+itoa(id), url.Values{
		"title": {"Church of the Light"},
		"slug":  {"church-of-the-light"},
		"post":  {"Light is **everything**.\n\n<script>alert(1)</script>\n\n[bad](javascript:alert(1))"},
	})
	require.Equal(t, http.StatusSeeOther, res.status, res.body)

	body := p.get("/works/" + itoa(id) + "/church-of-the-light").body
	assert.Contains(t, body, "<strong>everything</strong>")
	assert.NotContains(t, body, "<script>alert")
	assert.NotContains(t, body, "javascript:")
}

func TestCuratorEditsAnEntrysLinks(t *testing.T) {
	p := newDevPortal(t)
	id := p.createEntry("Church of the Light", 1989)
	path := "/curate/entries/" + itoa(id)
	for _, name := range []string{"first", "second"} {
		res := p.post(path+"/links", url.Values{"url": {"https://example.org/" + name}, "title": {name + " essay"}})
		require.Equal(t, http.StatusSeeOther, res.status, res.body)
	}
	resources, err := p.store.Resources(context.Background(), id)
	require.NoError(t, err)
	require.Len(t, resources, 2)
	first, second := itoa(resources[0].ID), itoa(resources[1].ID)

	res := p.post("/curate/links/"+second+"/move", url.Values{"direction": {"up"}})
	require.Equal(t, http.StatusSeeOther, res.status)
	public := p.get("/works/" + itoa(id) + "/church-of-the-light").body
	assert.Less(t, strings.Index(public, "second essay"), strings.Index(public, "first essay"))

	res = p.post("/curate/links/"+first, url.Values{"url": {"https://example.org/first"}, "title": {"first essay"}, "annotation": {"Worth reading."}})
	require.Equal(t, http.StatusSeeOther, res.status)
	assert.Contains(t, p.get("/works/"+itoa(id)+"/church-of-the-light").body, "Worth reading.")

	res = p.post("/curate/links/"+first+"/delete", url.Values{})
	require.Equal(t, http.StatusSeeOther, res.status)
	public = p.get("/works/" + itoa(id) + "/church-of-the-light").body
	assert.NotContains(t, public, "first essay")
	assert.Contains(t, public, "second essay")

	res = p.post(path+"/links", url.Values{"url": {"ftp://example.org/x"}})
	assert.Equal(t, http.StatusBadRequest, res.status)
	assert.Contains(t, res.body, "is not a web address")
}

func TestThemes(t *testing.T) {
	theme := fstest.MapFS{"theme.css": {Data: []byte(":root { --portal-color-text: #123; }")}}
	p := newPortal(t, openStore(t), Config{DevUser: "curator", Theme: theme})
	res := p.get("/theme/theme.css")
	assert.Equal(t, http.StatusOK, res.status)
	assert.Contains(t, res.body, "--portal-color-text: #123")
	page := p.get("/").body
	assert.Contains(t, page, `href="/static/public.css"`)
	assert.Contains(t, page, `href="/theme/theme.css"`)

	_, err := NewHandler(Config{Store: openStore(t), Title: "x", Theme: fstest.MapFS{}})
	assert.ErrorContains(t, err, "theme.css")
}

func TestSlugify(t *testing.T) {
	for title, slug := range map[string]string{
		"Church of the Light":  "church-of-the-light",
		"Église de la Lumière": "eglise-de-la-lumiere",
		"  4x4 House!  ":       "4x4-house",
		"光の教会":                 "entry",
	} {
		assert.Equal(t, slug, slugify(title), title)
	}
}
