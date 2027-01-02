package web

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var markup = regexp.MustCompile(`<[^>]*>`)

// sourcesText is the Sources page as it reads, without its header.
func (p *testPortal) sourcesText() string {
	p.t.Helper()
	page := p.get("/curate/sources")
	require.Equal(p.t, http.StatusOK, page.status)
	_, main, _ := strings.Cut(page.body, "<main")
	return strings.Join(strings.Fields(markup.ReplaceAllString("<main"+main, " ")), " ")
}

func TestSourcesSayWhatBecameOfTheirPictures(t *testing.T) {
	site, commonsAPI := imageSite(t)
	openverse := newOpenverseSite(t)
	openverse.results = []map[string]any{
		openverse.picture("1", "Koshino House", "Ann"), openverse.picture("2", "Koshino House", "Ben"),
		openverse.picture("3", "Koshino House", "Cas"),
	}
	p, worker := openImaging(t, openverse, commonsAPI)
	assert.Contains(t, p.sourcesText(), "Latest run None yet. Images None proposed yet.")

	id := itoa(p.createEntry("Koshino House", 1984))
	require.Equal(t, http.StatusSeeOther, p.post("/curate/entries/"+id+"/open-images", nil).status)
	importOnce(t, worker)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/entries/"+id+"/image-imports", url.Values{"url": {site + "/missing"}}).status)
	importOnce(t, worker)
	proposed, err := p.store.ProposedImages(context.Background())
	require.NoError(t, err)
	require.Len(t, proposed, 3)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/images/"+itoa(proposed[0].ID)+"/approve",
		url.Values{"entry": {id}, "licence": {"open"}}).status)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/images/"+itoa(proposed[1].ID)+"/reject", nil).status)

	text := p.sourcesText()
	assert.Contains(t, text, "Proposed 3 pictures for Koshino House.")
	assert.Contains(t, text, "Images 1 approved, 1 rejected, 1 waiting.")
	assert.Contains(t, text, "Failed. For Koshino House. the address answered 404 Not Found", "pages have their own run")
	assert.Equal(t, 2, strings.Count(text, "Images None proposed yet."), "and their own count, as Commons does")

	// A picture removed after it was approved was no good either.
	require.Equal(t, http.StatusSeeOther, p.post("/curate/images/"+itoa(proposed[0].ID)+"/delete", nil).status)
	assert.Contains(t, p.sourcesText(), "Images 0 approved, 2 rejected, 1 waiting.")
}

func TestSourcesSayHowSearchesAndFeedsDo(t *testing.T) {
	site := foundSite(t)
	brave := newBraveAPI(t, nil)
	brave.down = true
	p, worker := searching(t, `"budget": {"currency": "USD", "monthly": 1},
		"search": {"provider": "brave", "price_per_query": 0.005, "endpoint": "`+brave.url+`"},
		"monitoring": {"queries": [{"query": "Tadao Ando"}], "feeds": [{"url": "`+site+`/feed.xml", "match": ["ando"]}]}`,
		&clock{now: testNow})
	p.createEntry("Church of the Light", 1989)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/monitoring", nil).status)
	searchOnce(t, worker)
	drainSubmissions(t, worker)
	proposals, err := p.store.PendingProposals(context.Background())
	require.NoError(t, err)
	require.Len(t, proposals, 1)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/proposals/"+itoa(proposals[0].ID)+"/reject", nil).status)

	text := p.sourcesText()
	assert.Contains(t, text, "19 December 2026: Found 1 page, 1 new. The search &#34;Tadao Ando&#34;: Brave answered 503 Service Unavailable.")
	_, feeds, found := strings.Cut(text, "Feeds Gives")
	require.True(t, found)
	feeds, curators, _ := strings.Cut(feeds, "Curators Submit")
	assert.Contains(t, feeds, "Links 0 approved, 1 rejected.")
	assert.NotContains(t, curators, "1 rejected", "curators did not submit it")
	assert.Contains(t, p.get("/curate/sources").body, `href="/curate/monitoring"`)
}

func TestSourcesNameOnlyWhatThePortalUses(t *testing.T) {
	text := newDevPortal(t).sourcesText()
	for _, name := range []string{"Wikidata", "Nominatim", "Brave", "Openverse", "Feeds", "Filling in entries"} {
		assert.NotContains(t, strings.ReplaceAll(text, "those Wikidata names", ""), name)
	}
	assert.Contains(t, text, "Curators")
}
