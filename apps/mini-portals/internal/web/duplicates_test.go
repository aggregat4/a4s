package web

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
)

func TestEntriesThatShareANameAreMerged(t *testing.T) {
	p := newDevPortal(t)
	ctx := context.Background()
	church, err := p.store.CreateEntry(ctx, store.EntryInput{Title: "Church of the Light", Slug: "church-of-the-light",
		Year: 1989, Aliases: []string{"光の教会"}})
	require.NoError(t, err)
	kasugaoka, err := p.store.CreateEntry(ctx, store.EntryInput{Title: "Ibaraki Kasugaoka Church", Slug: "ibaraki-kasugaoka-church",
		Type: "chapel", Aliases: []string{"光の教会"}, Post: "A chapel in Ibaraki."})
	require.NoError(t, err)
	p.createEntry("Row House in Sumiyoshi", 1976)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/entries/"+itoa(church)+"/links",
		url.Values{"url": {"https://example.org/essay"}, "title": {"An essay"}}).status)
	for _, path := range []string{"/essay", "/visit"} {
		require.Equal(t, http.StatusSeeOther, p.post("/curate/entries/"+itoa(kasugaoka)+"/links",
			url.Values{"url": {"https://example.org" + path}, "title": {"Page " + path}}).status)
	}
	require.Equal(t, http.StatusSeeOther, p.upload("/curate/entries/"+itoa(kasugaoka)+"/images", photo(t, 900, 600, 10),
		url.Values{"alt": {"The cross of light"}, "licence": {"permission"}, "published": {"on"}}).status)

	// The health page pairs them by the name they share.
	health := p.get("/curate/health").body
	assert.Contains(t, health, "Possible duplicates (1)")
	assert.Contains(t, health, "Both are called 光の教会.")
	assert.Contains(t, health, `action="/curate/entries/`+itoa(kasugaoka)+`/merge"`)

	res := p.post("/curate/entries/"+itoa(kasugaoka)+"/merge", url.Values{"into": {itoa(kasugaoka)}})
	assert.Equal(t, http.StatusBadRequest, res.status)
	assert.Contains(t, res.body, "An entry cannot be merged into itself.")
	require.Equal(t, http.StatusSeeOther, p.post("/curate/entries/"+itoa(kasugaoka)+"/merge",
		url.Values{"into": {itoa(church)}}).status)

	// The church has both entries' links, images and names, and what it
	// lacked; its own values stay.
	merged, err := p.store.Entry(ctx, church)
	require.NoError(t, err)
	assert.Equal(t, []string{"光の教会", "Ibaraki Kasugaoka Church"}, merged.Aliases)
	assert.Equal(t, 1989, merged.Year)
	assert.Equal(t, "chapel", merged.Type)
	assert.Equal(t, "A chapel in Ibaraki.", merged.Post)
	links, err := p.store.Resources(ctx, church)
	require.NoError(t, err)
	var addresses []string
	for _, l := range links {
		addresses = append(addresses, l.URL)
	}
	assert.Equal(t, []string{"https://example.org/essay", "https://example.org/visit"}, addresses, "the same link once")
	images, err := p.store.EntryImages(ctx, church, true)
	require.NoError(t, err)
	assert.Len(t, images, 1)

	// The merged entry's address leads to the church; it is kept as
	// discarded, and cannot be restored.
	old := p.get("/works/" + itoa(kasugaoka) + "/ibaraki-kasugaoka-church")
	assert.Equal(t, http.StatusMovedPermanently, old.status)
	assert.Equal(t, "/works/"+itoa(church)+"/church-of-the-light", old.header.Get("Location"))
	health = p.get("/curate/health").body
	assert.NotContains(t, health, "Possible duplicates")
	assert.Contains(t, health, "Merged into Church of the Light.")
	res = p.post("/curate/entries/"+itoa(kasugaoka)+"/restore", nil)
	assert.Equal(t, http.StatusBadRequest, res.status)
	assert.Contains(t, res.body, "A merged entry is part of Church of the Light now and cannot be restored.")
}

func TestEntriesThatAreNotTheSameStayApart(t *testing.T) {
	p := newDevPortal(t)
	ctx := context.Background()
	first, err := p.store.CreateEntry(ctx, store.EntryInput{Title: "Museum of Wood", Slug: "museum-of-wood", Year: 1994})
	require.NoError(t, err)
	second, err := p.store.CreateEntry(ctx, store.EntryInput{Title: "Museum of Wood", Slug: "museum-of-wood-2", Year: 2010})
	require.NoError(t, err)
	assert.Contains(t, p.get("/curate/health").body, "Both are called Museum of Wood.")

	require.Equal(t, http.StatusSeeOther, p.post("/curate/entries/"+itoa(second)+"/distinct",
		url.Values{"from": {itoa(first)}}).status)
	assert.NotContains(t, p.get("/curate/health").body, "Possible duplicates")

	// Merging from the entry's own page needs no shared name.
	other := p.createEntry("Row House in Sumiyoshi", 1976)
	page := p.get("/curate/entries/" + itoa(other)).body
	assert.Contains(t, page, `<option value="`+itoa(first)+`">Museum of Wood (1994)</option>`)
}

func TestTwoPagesAboutOneNewWorkProposeItOnce(t *testing.T) {
	site := foundSite(t)
	brave := newBraveAPI(t, map[string][]string{"Tadao Ando": {site + "/newwork", site + "/newwork-again"}})
	p, worker := searching(t, `"budget": {"currency": "USD", "monthly": 1},
		"search": {"provider": "brave", "price_per_query": 0.005, "endpoint": "`+brave.url+`"},
		"monitoring": {"queries": [{"query": "Tadao Ando"}]}`, &clock{now: testNow})
	ctx := context.Background()
	require.Equal(t, http.StatusSeeOther, p.post("/curate/monitoring", nil).status)
	searchOnce(t, worker)
	drainSubmissions(t, worker)

	// The second page waits as a link for the work the first proposed.
	entries, err := p.store.PendingEntryProposals(ctx)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "Water Temple", entries[0].Title)
	proposals, err := p.store.PendingProposals(ctx)
	require.NoError(t, err)
	require.Len(t, proposals, 1)
	assert.Equal(t, site+"/newwork-again", proposals[0].URL)
	assert.Zero(t, proposals[0].EntryID)
	assert.Contains(t, p.get("/curate").body, `For the new entry <a href="/curate/new-entries#entry-proposal-`+
		strconv.FormatInt(entries[0].ID, 10)+`">Water Temple</a>, which waits under New entries.`)
	assert.NotContains(t, p.get("/curate").body, "No entry fits?", "a link waiting for a new entry does not offer another")

	// Approving the work gives the link its entry.
	res := p.post("/curate/entry-proposals/"+strconv.FormatInt(entries[0].ID, 10)+"/approve", url.Values{
		"title": {"Water Temple"}, "year": {"1991"}, "url": {site + "/newwork"}, "link_title": {"The temple"},
	})
	require.Equal(t, http.StatusSeeOther, res.status, res.body)
	proposals, err = p.store.PendingProposals(ctx)
	require.NoError(t, err)
	require.Len(t, proposals, 1)
	assert.NotZero(t, proposals[0].EntryID)
	assert.NotContains(t, p.get("/curate").body, "For the new entry")
}

func TestAProposedEntryThatSharesAnEntrysNameIsFlagged(t *testing.T) {
	p, worker := seeding(t)
	p.createEntry("Akita Museum of Art", 2013)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/seed", nil).status)
	seedOnce(t, worker)
	page := p.get("/curate/new-entries").body
	assert.Contains(t, page, "An entry is called Akita Museum of Art already:")
	assert.Equal(t, 1, strings.Count(page, "already:"), "the church is new")
}
