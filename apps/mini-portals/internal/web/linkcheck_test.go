package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/config"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/fetch"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/linkcheck"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
)

// linkSite serves pages that live, die and come back: /gone is not found,
// /flaky fails once, /moved redirects, and robots.txt keeps robots out of
// /private.
func linkSite(t *testing.T) string {
	t.Helper()
	var mu sync.Mutex
	flaky := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			_, _ = w.Write([]byte("User-agent: *\nDisallow: /private\n"))
		case "/alive", "/other":
			_, _ = w.Write([]byte("<!doctype html><title>Alive</title><p>Still here.</p>"))
		case "/moved":
			http.Redirect(w, r, "/alive", http.StatusMovedPermanently)
		case "/flaky":
			mu.Lock()
			flaky++
			first := flaky == 1
			mu.Unlock()
			if first {
				http.Error(w, "down", http.StatusInternalServerError)
				return
			}
			_, _ = w.Write([]byte("<!doctype html><title>Back</title><p>Back again.</p>"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server.URL
}

// waybackAPI answers like the Wayback Machine's availability API: it has
// a copy of every page whose address ends in /gone.
func waybackAPI(t *testing.T) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("url")
		snapshots := map[string]any{}
		if len(page) > 5 && page[len(page)-5:] == "/gone" {
			snapshots["closest"] = map[string]any{"available": true, "status": "200", "timestamp": "20200101000000",
				"url": "http://web.archive.org/web/20200101000000/" + page}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"url": page, "archived_snapshots": snapshots})
	}))
	t.Cleanup(server.Close)
	return server.URL
}

// linkChecking runs a dev portal and the link checker a test drives.
func linkChecking(t *testing.T, now *clock) (*testPortal, *linkcheck.Checker) {
	t.Helper()
	db, err := store.Open(":memory:", now.Now)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	fetcher := fetch.New(fetch.Options{
		UserAgent: "MiniPortals/1 (test)", MaxBytes: 1 << 20, Timeout: 5 * time.Second, AllowPrivate: true, Now: now.Now,
	})
	checker := linkcheck.New(db, fetcher, config.Links{EveryDays: 30, Archive: waybackAPI(t)})
	return newPortal(t, db, Config{DevUser: "curator"}), checker
}

// checkAll checks every link that is due, and returns how many it checked.
func checkAll(t *testing.T, checker *linkcheck.Checker) int {
	t.Helper()
	checked := 0
	for {
		worked, err := checker.CheckNext(context.Background())
		require.NoError(t, err)
		if !worked {
			return checked
		}
		checked++
	}
}

func TestDeadLinksPointToTheirArchivedCopy(t *testing.T) {
	site := linkSite(t)
	now := &clock{now: testNow}
	p, checker := linkChecking(t, now)
	church := p.createEntry("Church of the Light", 1989)
	entryPage := "/curate/entries/" + itoa(church)
	for _, path := range []string{"/alive", "/gone", "/flaky", "/moved", "/private"} {
		require.Equal(t, http.StatusSeeOther, p.post(entryPage+"/links",
			url.Values{"url": {site + path}, "title": {"Page " + path}}).status)
	}
	public := "/works/" + itoa(church) + "/church-of-the-light"

	// The first check finds two failing; one failure is not death.
	assert.Equal(t, 5, checkAll(t, checker))
	assert.Zero(t, checkAll(t, checker), "nothing is due again the same day")
	assert.Contains(t, p.get(public).body, `href="`+site+`/gone"`)
	assert.NotContains(t, p.get("/curate/health").body, "Dead links")
	page := p.get(entryPage).body
	assert.Contains(t, page, "Checked on 19 December 2026: answered 404 Not Found; checked again in a day.")
	assert.Contains(t, page, "Checked on 19 December 2026: robots.txt asks robots not to read it.")

	// A day later the failing ones are checked again: the flaky page is
	// back, the gone one is dead and points to its archived copy.
	now.Advance(24 * time.Hour)
	assert.Equal(t, 2, checkAll(t, checker))
	archived := "https://web.archive.org/web/20200101000000/" + site + "/gone"
	body := p.get(public).body
	assert.Contains(t, body, `<a class="resource-link" href="`+archived+`">Page /gone</a>`)
	assert.Contains(t, body, `<span class="resource-archived">Archived copy; the page is gone.</span>`)
	assert.Contains(t, body, `href="`+site+`/flaky"`)
	health := p.get("/curate/health").body
	assert.Contains(t, health, "Dead links (1)")
	assert.Contains(t, health, "Gone since 20 December 2026: answered 404 Not Found.")
	assert.Contains(t, p.get(entryPage).body, `Gone since 20 December 2026: answered 404 Not Found. <a href="`+archived+`">Archived copy</a>`)

	// Corrected by the curator, the link is checked afresh.
	links, err := p.store.Resources(context.Background(), church)
	require.NoError(t, err)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/links/"+itoa(links[1].ID),
		url.Values{"url": {site + "/other"}, "title": {"Page /gone"}}).status)
	assert.NotContains(t, p.get("/curate/health").body, "Dead links")
	assert.Contains(t, p.get(public).body, `href="`+site+`/other"`)
	assert.Equal(t, 1, checkAll(t, checker))

	// The rest are checked again a month after their last check.
	now.Advance(29 * 24 * time.Hour)
	assert.Equal(t, 3, checkAll(t, checker))
	now.Advance(24 * time.Hour)
	assert.Equal(t, 2, checkAll(t, checker))
}

func TestLinksOfDiscardedEntriesAreNotChecked(t *testing.T) {
	site := linkSite(t)
	p, checker := linkChecking(t, &clock{now: testNow})
	church := p.createEntry("Church of the Light", 1989)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/entries/"+itoa(church)+"/links",
		url.Values{"url": {site + "/alive"}}).status)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/entries/"+itoa(church)+"/discard",
		url.Values{"reason": {"A duplicate."}}).status)
	assert.Zero(t, checkAll(t, checker))
}
