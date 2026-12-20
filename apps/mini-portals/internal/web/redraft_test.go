package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/config"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/linkcheck"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/submit"
)

// changingSite serves /church with text a test changes.
func changingSite(t *testing.T) (string, func(text string)) {
	t.Helper()
	var mu sync.Mutex
	text := "The chapel in Ibaraki by Tadao Ando, where daylight enters through a cross cut into the wall."
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			_, _ = w.Write([]byte("User-agent: *\nAllow: /\n"))
		case "/church":
			mu.Lock()
			current := text
			mu.Unlock()
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<!doctype html><html><head><title>Church of the Light</title></head><body><article><p>` +
				current + `</p></article></body></html>`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server.URL, func(changed string) {
		mu.Lock()
		defer mu.Unlock()
		text = changed
	}
}

// redrafting runs a portal that drafts and checks links, on a clock the
// test moves.
func redrafting(t *testing.T, now *clock) (*testPortal, *submit.Worker, *linkcheck.Checker) {
	t.Helper()
	p, worker := searching(t, `"budget": {"currency": "USD", "monthly": 1},
		"search": {"provider": "brave", "price_per_query": 0.005}`, now)
	return p, worker, linkcheck.New(p.store, worker.Fetcher, config.Links{EveryDays: 30, Archive: waybackAPI(t)})
}

const renovated = "The chapel in Ibaraki by Tadao Ando, renovated in 2026, where daylight enters through a cross cut into the wall."

func TestAnAnnotationWhosePageChangedIsFlaggedAndRedrafted(t *testing.T) {
	site, change := changingSite(t)
	now := &clock{now: testNow}
	p, worker, checker := redrafting(t, now)
	church := p.createEntry("Church of the Light", 1989)
	entryPage := "/curate/entries/" + itoa(church)

	// The link's annotation is drafted from its page, and approved.
	require.Equal(t, http.StatusSeeOther, p.post("/curate/submissions", url.Values{"url": {site + "/church"}}).status)
	work(t, worker)
	proposals, err := p.store.PendingProposals(context.Background())
	require.NoError(t, err)
	require.Len(t, proposals, 1)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/proposals/"+itoa(proposals[0].ID)+"/approve", url.Values{
		"entry": {itoa(church)}, "url": {proposals[0].URL}, "title": {"Chapel"}, "annotation": {proposals[0].Annotation},
	}).status)
	links, err := p.store.Resources(context.Background(), church)
	require.NoError(t, err)
	require.Len(t, links, 1)
	link := itoa(links[0].ID)

	// Checked while the page is as it was, nothing is flagged.
	assert.Equal(t, 1, checkAll(t, checker))
	assert.NotContains(t, p.get("/curate/health").body, "Pages changed")
	assert.NotContains(t, p.get(entryPage).body, "The page changed since")

	// The page changes; the next check, a month later, finds it.
	change(renovated)
	now.Advance(31 * 24 * time.Hour)
	assert.Equal(t, 1, checkAll(t, checker))
	health := p.get("/curate/health").body
	assert.Contains(t, health, "Pages changed (1)")
	assert.Contains(t, health, "Chapel, for its annotation")
	assert.Contains(t, p.get(entryPage).body, "The page changed since this annotation was drafted from it.")

	// Redrafting a selection shows its cost first, a link at a time.
	plan := p.post("/curate/annotation-drafts", url.Values{"entry": {itoa(church)}, "changed": {"yes"}})
	require.Equal(t, http.StatusOK, plan.status)
	assert.Contains(t, plan.body, "Redraft the annotations of 1 entry")
	assert.Regexp(t, `This costs at most <strong>USD 0\.\d{4}</strong>, USD 0\.\d{4} a link`, plan.body)
	assert.Contains(t, plan.body, `<input type="hidden" name="changed" value="yes">`)
	drafts, err := p.store.OpenAnnotationDrafts(context.Background(), church)
	require.NoError(t, err)
	assert.Empty(t, drafts, "nothing is redrafted before the curator confirms")
	require.Equal(t, http.StatusSeeOther, p.post("/curate/annotation-drafts",
		url.Values{"entry": {itoa(church)}, "changed": {"yes"}, "confirm": {"yes"}}).status)
	assert.Contains(t, p.get(entryPage).body, "Waiting to redraft the annotation.")
	again := p.post("/curate/links/"+link+"/redraft", nil)
	assert.Equal(t, http.StatusBadRequest, again.status)
	assert.Contains(t, again.body, "The annotation is being redrafted already.")
	redraftOnce(t, worker)

	// The redraft is shown against the annotation, and waits for review.
	page := p.get(entryPage).body
	assert.Contains(t, page, "How daylight enters the <del>chapel.</del><ins>chapel, renovated in 2026.</ins>")
	assert.Contains(t, p.get("/curate/health").body, "Church of the Light</a> <span class=\"muted\">· 1 annotation")
	links, err = p.store.Resources(context.Background(), church)
	require.NoError(t, err)
	assert.Equal(t, "How daylight enters the chapel.", links[0].Annotation, "nothing changes until it is approved")

	drafts, err = p.store.OpenAnnotationDrafts(context.Background(), church)
	require.NoError(t, err)
	require.Contains(t, drafts, links[0].ID)
	approved := drafts[links[0].ID]
	require.Equal(t, http.StatusSeeOther, p.post("/curate/annotation-drafts/"+itoa(approved.ID)+"/approve", nil).status)
	assert.Contains(t, p.follow("/works/"+itoa(church)).body, "How daylight enters the chapel, renovated in 2026.")
	// The annotation is drafted from the page as it is now.
	health = p.get("/curate/health").body
	assert.NotContains(t, health, "Pages changed")
	assert.NotContains(t, health, "Drafts to review")
	assert.NotContains(t, p.get(entryPage).body, "The page changed since")

	// A redraft made before the annotation was edited cannot replace it.
	require.Equal(t, http.StatusSeeOther, p.post("/curate/links/"+link+"/redraft", nil).status)
	redraftOnce(t, worker)
	drafts, err = p.store.OpenAnnotationDrafts(context.Background(), church)
	require.NoError(t, err)
	assert.Equal(t, approved.SnapshotID, drafts[links[0].ID].SnapshotID, "a page read again unchanged is not kept again")
	require.Equal(t, http.StatusSeeOther, p.post("/curate/links/"+link, url.Values{
		"url": {site + "/church"}, "title": {"Chapel"}, "annotation": {"Edited by hand."}}).status)
	assert.Contains(t, p.get(entryPage).body, "The annotation changed since this redraft was made.")
	drafts, err = p.store.OpenAnnotationDrafts(context.Background(), church)
	require.NoError(t, err)
	stale := itoa(drafts[links[0].ID].ID)
	assert.Equal(t, http.StatusConflict, p.post("/curate/annotation-drafts/"+stale+"/approve", nil).status)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/annotation-drafts/"+stale+"/reject", nil).status)
	assert.NotContains(t, p.get(entryPage).body, "Approve the redraft")
}

func TestAPostWhosePagesChangedIsFlaggedUntilItStillHolds(t *testing.T) {
	site, change := changingSite(t)
	now := &clock{now: testNow}
	p, worker, checker := redrafting(t, now)
	church := p.createEntry("Church of the Light", 1989)
	entryPage := "/curate/entries/" + itoa(church)
	// A link a curator added: its annotation was drafted from no page.
	require.Equal(t, http.StatusSeeOther, p.post(entryPage+"/links", url.Values{
		"url": {site + "/church"}, "title": {"Chapel"}, "annotation": {"By hand."}}).status)

	// The post is drafted from the page, read for it, and approved.
	require.Equal(t, http.StatusSeeOther, p.post(entryPage+"/post-drafts", nil).status)
	draftPostOnce(t, worker)
	d, ok, err := p.store.OpenPostDraft(context.Background(), church)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/post-drafts/"+itoa(d.ID)+"/approve", nil).status)

	assert.Equal(t, 1, checkAll(t, checker))
	assert.NotContains(t, p.get("/curate/health").body, "Pages changed")

	change(renovated)
	now.Advance(31 * 24 * time.Hour)
	assert.Equal(t, 1, checkAll(t, checker))
	health := p.get("/curate/health").body
	assert.Contains(t, health, "Pages changed (1)")
	assert.Contains(t, health, "Chapel, for its post")
	page := p.get(entryPage).body
	assert.Contains(t, page, "Pages changed since the post was drafted from them:")
	assert.NotContains(t, page, "The page changed since this annotation", "the annotation was written by hand")

	// The curator finds the post still holds.
	require.Equal(t, http.StatusSeeOther, p.post(entryPage+"/keep-post", nil).status)
	assert.NotContains(t, p.get("/curate/health").body, "Pages changed")
	assert.NotContains(t, p.get(entryPage).body, "Pages changed since the post")

	// A page that did not change since is not kept again.
	links, err := p.store.Resources(context.Background(), church)
	require.NoError(t, err)
	before, err := p.store.LinkPageOf(context.Background(), links[0].ID)
	require.NoError(t, err)
	now.Advance(31 * 24 * time.Hour)
	assert.Equal(t, 1, checkAll(t, checker))
	after, err := p.store.LinkPageOf(context.Background(), links[0].ID)
	require.NoError(t, err)
	assert.Equal(t, before.ReadID, after.ReadID)
	assert.NotContains(t, p.get("/curate/health").body, "Pages changed")
}

func redraftOnce(t *testing.T, worker *submit.Worker) {
	t.Helper()
	worked, err := worker.RedraftAnnotationNext(context.Background())
	require.NoError(t, err)
	require.True(t, worked)
}
