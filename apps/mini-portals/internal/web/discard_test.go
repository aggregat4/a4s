package web

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestADiscardedEntryIsHiddenAndRemembered(t *testing.T) {
	p, worker := seeding(t)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/seed", nil).status)
	seedOnce(t, worker)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/entry-proposals/"+entryProposalID(t, p.store, "Church of the Light")+"/approve", url.Values{
		"title": {"Church of the Light"}, "type": {"chapel"}, "year": {"1989"},
		"url": {"https://example.org/church"}, "link_title": {"An essay"},
	}).status)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/entry-proposals/"+entryProposalID(t, p.store, "Akita Museum of Art")+"/reject", nil).status)
	entries, err := p.store.Entries(context.Background())
	require.NoError(t, err)
	require.Len(t, entries, 1)
	church := itoa(entries[0].ID)
	require.Equal(t, http.StatusSeeOther, p.upload("/curate/entries/"+church+"/images", photo(t, 900, 600, 10),
		url.Values{"alt": {"The cross of light"}, "licence": {"permission"}, "published": {"on"}}).status)
	images, err := p.store.EntryImages(context.Background(), entries[0].ID, true)
	require.NoError(t, err)
	require.Len(t, images, 1)
	media := "/media/" + itoa(images[0].ID)
	public := "/works/" + church + "/church-of-the-light"
	require.Equal(t, http.StatusOK, p.get(public).status)

	// A reason is needed.
	res := p.post("/curate/entries/"+church+"/discard", url.Values{"reason": {" "}})
	assert.Equal(t, http.StatusBadRequest, res.status)
	assert.Contains(t, res.body, "Say why the entry is discarded.")
	res = p.post("/curate/entries/"+church+"/discard", url.Values{"reason": {"A chapel by another architect."}})
	require.Equal(t, http.StatusSeeOther, res.status)

	// The public site and its news leave it out, with its link and image.
	assert.NotContains(t, p.get("/").body, "Church of the Light")
	assert.Equal(t, http.StatusNotFound, p.get(public).status)
	assert.Equal(t, http.StatusNotFound, p.get(media).status)
	assert.Equal(t, http.StatusNotFound, p.get(media+"/thumb").status)
	assert.NotContains(t, p.get("/recent").body, "Church of the Light")
	assert.NotContains(t, p.get("/feed.xml").body, "Church of the Light")

	// Curators find it on the health page and on its own page, not among
	// the entries.
	assert.NotContains(t, p.get("/curate/entries").body, "Church of the Light")
	health := p.get("/curate/health").body
	assert.Contains(t, health, "Discarded entries (1)")
	assert.Contains(t, health, "A chapel by another architect.")
	assert.Contains(t, health, `<dt>Entries</dt><dd>0</dd>`)
	page := p.get("/curate/entries/" + church).body
	assert.Contains(t, page, "Discarded on 19 December 2026: A chapel by another architect.")
	assert.Contains(t, page, `action="/curate/entries/`+church+`/restore"`)

	// Seeding again does not bring it back.
	require.Equal(t, http.StatusSeeOther, p.post("/curate/seed", nil).status)
	seedOnce(t, worker)
	assert.Contains(t, p.get("/curate/new-entries").body, "found 2 works in Wikidata, none of them new.")

	// Restored, it is back as it was.
	require.Equal(t, http.StatusSeeOther, p.post("/curate/entries/"+church+"/restore", nil).status)
	assert.Contains(t, p.get("/").body, "Church of the Light")
	assert.Equal(t, http.StatusOK, p.get(media).status)
	assert.Contains(t, p.get("/recent").body, "Church of the Light")
	assert.NotContains(t, p.get("/curate/health").body, "Discarded entries")
	assert.Equal(t, http.StatusBadRequest, p.post("/curate/entries/"+church+"/restore", nil).status)
}

func TestPagesAboutADiscardedEntryAreNotProposedForIt(t *testing.T) {
	site := foundSite(t)
	brave := newBraveAPI(t, map[string][]string{"Tadao Ando": {site + "/church"}})
	p, worker := searching(t, `"budget": {"currency": "USD", "monthly": 1},
		"search": {"provider": "brave", "price_per_query": 0.005, "endpoint": "`+brave.url+`"},
		"monitoring": {"queries": [{"query": "Tadao Ando"}]}, "finding": {}`, &clock{now: testNow})
	church := p.createEntry("Church of the Light", 1989)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/entries/"+itoa(church)+"/discard",
		url.Values{"reason": {"Not a work of the architect."}}).status)
	res := p.post("/curate/entries/"+itoa(church)+"/find-sources", nil)
	assert.Equal(t, http.StatusBadRequest, res.status)
	assert.Contains(t, res.body, "A discarded entry is not searched for.")

	// A found page about it is left out.
	require.Equal(t, http.StatusSeeOther, p.post("/curate/monitoring", nil).status)
	searchOnce(t, worker)
	drainSubmissions(t, worker)
	proposals, err := p.store.PendingProposals(context.Background())
	require.NoError(t, err)
	assert.Empty(t, proposals)
	assert.Contains(t, p.get("/curate/monitoring").body, "1 of those was off topic")

	// A page a curator submits waits for review, with no entry and a note.
	require.Equal(t, http.StatusSeeOther, p.post("/curate/submissions", url.Values{"url": {site + "/review"}}).status)
	drainSubmissions(t, worker)
	proposals, err = p.store.PendingProposals(context.Background())
	require.NoError(t, err)
	require.Len(t, proposals, 1)
	assert.Zero(t, proposals[0].EntryID)
	assert.Contains(t, proposals[0].Reason, "It is about Church of the Light, which was discarded: Not a work of the architect.")
}
