package web

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/research"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
)

func researchOnce(t *testing.T, p *testPortal, worker interface {
	ResearchNext(context.Context) (bool, error)
}) {
	t.Helper()
	worked, err := worker.ResearchNext(context.Background())
	require.NoError(t, err)
	require.True(t, worked)
}

func TestResearchWritesAKeptPrecisAndSuggestsCorrections(t *testing.T) {
	site := foundSite(t)
	brave := newBraveAPI(t, nil)
	p, worker := searching(t, `"budget": {"currency": "USD", "monthly": 1, "curation": 0.4},
		"search": {"provider": "brave", "price_per_query": 0.005, "endpoint": "`+brave.url+`"},
		"finding": {"names": 1}`, &clock{now: testNow})
	where := []store.Location{{Latitude: 34.8186, Longitude: 135.5372}}
	church, err := p.store.CreateEntry(context.Background(), store.EntryInput{Title: "Church of the Light", Slug: "church-of-the-light",
		Year: 1988, Type: "building", Locations: where})
	require.NoError(t, err)
	entryPage := "/curate/entries/" + itoa(church)

	// A link drafted from a page, one added by hand, and one that is gone.
	require.Equal(t, http.StatusSeeOther, p.post("/curate/submissions", url.Values{"url": {site + "/church"}}).status)
	drainSubmissions(t, worker)
	proposals, err := p.store.PendingProposals(context.Background())
	require.NoError(t, err)
	require.Len(t, proposals, 1)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/proposals/"+strconv.FormatInt(proposals[0].ID, 10)+"/approve", url.Values{
		"entry": {itoa(church)}, "url": {proposals[0].URL}, "title": {"The chapel"}, "annotation": {"Light."},
	}).status)
	for _, path := range []string{"/review", "/missing"} {
		require.Equal(t, http.StatusSeeOther, p.post(entryPage+"/links", url.Values{"url": {site + path}, "title": {"Page " + path}}).status)
	}

	page := p.get(entryPage).body
	assert.Contains(t, page, "Each research costs at most USD 0.0")
	assert.Contains(t, page, "USD 0.0000 of USD 0.4000 spent this month")
	require.Equal(t, http.StatusSeeOther, p.post(entryPage+"/research", nil).status)
	assert.Contains(t, p.get(entryPage).body, "Waiting to research.")
	again := p.post(entryPage+"/research", nil)
	assert.Equal(t, http.StatusBadRequest, again.status)
	assert.Contains(t, again.body, "The entry is being researched already.")
	runs, err := p.store.SearchRuns(context.Background(), store.SearchFind, church, 1)
	require.NoError(t, err)
	require.Len(t, runs, 1, "research finds sources too")

	researchOnce(t, p, worker)
	page = p.get(entryPage).body
	assert.Contains(t, page, "Researched on 19 December 2026 by deepseek-v4-1-flash-1017 ("+research.PromptVersion+"). The work was built.")
	all, err := p.store.EntryResearch(context.Background(), church)
	require.NoError(t, err)
	require.Len(t, all, 1)
	rid := itoa(all[0].ID)
	// Citations link to the pages read; the gone page was not read.
	assert.Contains(t, page, `completed in 1989 <a href="#source-`+rid+`-1" rel="nofollow">[1]</a><a href="#source-`+rid+`-2" rel="nofollow">[2]</a>.`)
	assert.Contains(t, page, `<li id="source-`+rid+`-2"><a href="`+site+`/review">Church of the Light</a>`)
	assert.NotContains(t, page, `id="source-`+rid+`-3"`)
	// Only a correction to a field the entry has, with a value, is kept.
	assert.Contains(t, page, `<td><del>1988</del></td>`)
	assert.Contains(t, page, `<td><ins>1989</ins></td>`)
	assert.NotContains(t, page, "Not a field.")
	assert.NotContains(t, page, "Empty.")
	spent, err := p.store.MonthSpent(context.Background(), store.CurationPurposes...)
	require.NoError(t, err)
	assert.Positive(t, spent)

	// Nothing changes until the curator applies the correction.
	entry, err := p.store.Entry(context.Background(), church)
	require.NoError(t, err)
	assert.Equal(t, 1988, entry.Year)
	assert.Equal(t, http.StatusBadRequest, p.post("/curate/research/"+rid+"/apply", nil).status)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/research/"+rid+"/apply", url.Values{"field": {"year"}}).status)
	entry, err = p.store.Entry(context.Background(), church)
	require.NoError(t, err)
	assert.Equal(t, 1989, entry.Year)
	assert.Equal(t, where, entry.Locations, "a correction leaves the rest of the entry alone")
	assert.Contains(t, p.get(entryPage).body, "Suggested corrections, applied on 19 December 2026")

	// Research again keeps the earlier précis.
	require.Equal(t, http.StatusSeeOther, p.post(entryPage+"/research", nil).status)
	researchOnce(t, p, worker)
	page = p.get(entryPage).body
	assert.Contains(t, page, "Earlier research")
	assert.Contains(t, page, `<a href="/curate/research/`+rid+`">19 December 2026</a>, corrections applied`)
	older := p.get("/curate/research/" + rid).body
	assert.Contains(t, older, "Corrections applied on 19 December 2026.")
	assert.Contains(t, older, "Ibaraki Kasugaoka Church")
}

func TestResearchStaysWithinTheCurationBudget(t *testing.T) {
	site := foundSite(t)
	p, worker := searching(t, `"budget": {"currency": "USD", "monthly": 1, "curation": 0.000001},
		"search": {"provider": "brave", "price_per_query": 0.005}`, &clock{now: testNow})
	church := p.createEntry("Church of the Light", 1989)
	entryPage := "/curate/entries/" + itoa(church)
	require.Equal(t, http.StatusSeeOther, p.post(entryPage+"/links", url.Values{"url": {site + "/church"}, "title": {"Chapel"}}).status)
	require.Equal(t, http.StatusSeeOther, p.post(entryPage+"/research", nil).status)
	researchOnce(t, p, worker)
	assert.Contains(t, p.get(entryPage).body, "Research failed on 19 December 2026: Researching would go over this month&#39;s budget for curation.")
}

func TestAnEntryWithoutReadableLinksIsNotResearched(t *testing.T) {
	p, worker := searching(t, `"budget": {"currency": "USD", "monthly": 1},
		"search": {"provider": "brave", "price_per_query": 0.005}`, &clock{now: testNow})
	church := p.createEntry("Church of the Light", 1989)
	entryPage := "/curate/entries/" + itoa(church)
	require.Equal(t, http.StatusSeeOther, p.post(entryPage+"/research", nil).status)
	researchOnce(t, p, worker)
	assert.Contains(t, p.get(entryPage).body, "find sources first")
}

func TestResearchOnASelectionShowsItsCostFirst(t *testing.T) {
	site := foundSite(t)
	p, worker := searching(t, `"budget": {"currency": "USD", "monthly": 1, "curation": 0.03},
		"search": {"provider": "brave", "price_per_query": 0.005}`, &clock{now: testNow})
	var ids []string
	for _, title := range []string{"Church of the Light", "Water Temple"} {
		entryID := p.createEntry(title, 1989)
		// As if seeded: not verified yet.
		require.NoError(t, p.store.VerifyEntry(context.Background(), entryID, false))
		require.Equal(t, http.StatusSeeOther, p.post("/curate/entries/"+itoa(entryID)+"/links",
			url.Values{"url": {site + "/church"}, "title": {"Chapel"}}).status)
		ids = append(ids, itoa(entryID))
	}
	health := p.get("/curate/health").body
	assert.Contains(t, health, `<input type="checkbox" name="entry" value="`+ids[0]+`"`)
	assert.NotContains(t, health, "research failed", "entries not researched yet say nothing")

	// Choosing shows what it can cost; nothing is queued yet.
	plan := p.post("/curate/research", url.Values{"entry": ids})
	require.Equal(t, http.StatusOK, plan.status)
	assert.Contains(t, plan.body, "Research 2 entries")
	assert.Regexp(t, `This costs at most <strong>USD 0\.\d{4}</strong>, USD 0\.\d{4} an entry`, plan.body)
	assert.Contains(t, plan.body, "That is more than curation may still spend this month")
	latest, err := p.store.LatestResearch(context.Background())
	require.NoError(t, err)
	assert.Empty(t, latest)

	// Confirmed, both are researched.
	require.Equal(t, http.StatusSeeOther, p.post("/curate/research", url.Values{"entry": ids, "confirm": {"yes"}}).status)
	assert.Contains(t, p.get("/curate/health").body, "being researched")
	researchOnce(t, p, worker)
	researchOnce(t, p, worker)
	assert.Contains(t, p.get("/curate/health").body, "researched 19 December 2026")
}

func draftPostOnce(t *testing.T, worker interface {
	DraftPostNext(context.Context) (bool, error)
}) {
	t.Helper()
	worked, err := worker.DraftPostNext(context.Background())
	require.NoError(t, err)
	require.True(t, worked)
}

func TestTheModelDraftsAPostThatACuratorReviewsAsADiff(t *testing.T) {
	site := foundSite(t)
	p, worker := searching(t, `"budget": {"currency": "USD", "monthly": 1},
		"search": {"provider": "brave", "price_per_query": 0.005}`, &clock{now: testNow})
	church := p.createEntry("Church of the Light", 1989)
	entryPage := "/curate/entries/" + itoa(church)
	require.Equal(t, http.StatusSeeOther, p.post(entryPage, url.Values{"title": {"Church of the Light"}, "year": {"1989"}, "post": {"A chapel."}}).status)
	require.Equal(t, http.StatusSeeOther, p.post(entryPage+"/links", url.Values{"url": {site + "/church"}, "title": {"Chapel"}}).status)
	require.Equal(t, http.StatusSeeOther, p.post(entryPage+"/research", nil).status)
	researchOnce(t, p, worker)

	page := p.get(entryPage).body
	assert.Contains(t, page, "Each draft costs at most USD 0.0")
	require.Equal(t, http.StatusSeeOther, p.post(entryPage+"/post-drafts", nil).status)
	assert.Contains(t, p.get(entryPage).body, "Waiting to draft.")
	again := p.post(entryPage+"/post-drafts", nil)
	assert.Equal(t, http.StatusBadRequest, again.status)
	assert.Contains(t, again.body, "The post is being drafted already.")
	draftPostOnce(t, worker)

	// The draft is shown against the post, with links only to its pages.
	page = p.get(entryPage).body
	all, err := p.store.EntryResearch(context.Background(), church)
	require.NoError(t, err)
	assert.Contains(t, page, `from the <a href="/curate/research/`+itoa(all[0].ID)+`">précis</a>`)
	assert.Contains(t, page, `<del>A</del><ins>The</ins> <del>chapel.</del><ins>chapel in Ibaraki was [completed in 1989](`+site+`/church).`)
	assert.Contains(t, page, `<a href="`+site+`/church" rel="nofollow">completed in 1989</a>`)
	assert.NotContains(t, page, "made-up.example", "a made-up source is no source")
	entry, err := p.store.Entry(context.Background(), church)
	require.NoError(t, err)
	assert.Equal(t, "A chapel.", entry.Post, "nothing changes until it is approved")

	d, ok, err := p.store.OpenPostDraft(context.Background(), church)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/post-drafts/"+itoa(d.ID)+"/approve", nil).status)
	assert.Contains(t, p.follow("/works/"+itoa(church)).body, `<a href="`+site+`/church" rel="nofollow">completed in 1989</a>`)
	assert.NotContains(t, p.get(entryPage).body, "Approve the draft")

	// A draft made before the post changed cannot replace it.
	require.Equal(t, http.StatusSeeOther, p.post(entryPage+"/post-drafts", url.Values{"instruction": {"shorter"}}).status)
	draftPostOnce(t, worker)
	require.Equal(t, http.StatusSeeOther, p.post(entryPage, url.Values{"title": {"Church of the Light"}, "year": {"1989"}, "post": {"Edited by hand."}}).status)
	page = p.get(entryPage).body
	assert.Contains(t, page, "asked to: “shorter”")
	assert.Contains(t, page, "The post changed since this draft was made.")
	d, ok, err = p.store.OpenPostDraft(context.Background(), church)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, http.StatusConflict, p.post("/curate/post-drafts/"+itoa(d.ID)+"/approve", nil).status)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/post-drafts/"+itoa(d.ID)+"/reject", nil).status)
	entry, err = p.store.Entry(context.Background(), church)
	require.NoError(t, err)
	assert.Equal(t, "Edited by hand.", entry.Post)
	assert.NotContains(t, p.get(entryPage).body, "asked to:")
}

func TestPostsAreDraftedForASelectionAfterSeeingTheCost(t *testing.T) {
	site := foundSite(t)
	p, worker := searching(t, `"budget": {"currency": "USD", "monthly": 1},
		"search": {"provider": "brave", "price_per_query": 0.005}`, &clock{now: testNow})
	church := p.createEntry("Church of the Light", 1989)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/entries/"+itoa(church)+"/links", url.Values{"url": {site + "/church"}, "title": {"Chapel"}}).status)
	assert.Contains(t, p.get("/curate/entries").body, `<input type="checkbox" name="entry" value="`+itoa(church)+`"`)

	plan := p.post("/curate/post-drafts", url.Values{"entry": {itoa(church)}})
	require.Equal(t, http.StatusOK, plan.status)
	assert.Contains(t, plan.body, "Draft posts for 1 entry")
	assert.Contains(t, plan.body, `name="instruction"`)
	_, ok, err := p.store.OpenPostDraft(context.Background(), church)
	require.NoError(t, err)
	assert.False(t, ok, "nothing is drafted before the curator confirms")

	require.Equal(t, http.StatusSeeOther, p.post("/curate/post-drafts", url.Values{
		"entry": {itoa(church)}, "instruction": {"shorter"}, "confirm": {"yes"}}).status)
	// Without research, the post is drafted from the links, read again.
	draftPostOnce(t, worker)
	d, ok, err := p.store.OpenPostDraft(context.Background(), church)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "ready", d.State)
	assert.Equal(t, "A chapel [of 1989]("+site+"/church).", d.Post)
	assert.Zero(t, d.ResearchID)
}
