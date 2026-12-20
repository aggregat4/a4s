package web

import (
	"context"
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/config"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/draft"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/fetch"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/monitor"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/research"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/search"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/submit"
)

// foundSite has pages about the Church of the Light, a page about
// something else, and an architecture feed.
func foundSite(t *testing.T) string {
	t.Helper()
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := func(title, text string) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<!doctype html><html><head><title>` + title + `</title></head><body><article><p>` +
				text + `</p></article></body></html>`))
		}
		switch r.URL.Path {
		case "/robots.txt":
			_, _ = w.Write([]byte("User-agent: *\nAllow: /\n"))
		case "/church", "/review", "/known", "/newwork", "/newwork-again":
			page("Church of the Light", "The chapel in Ibaraki by Tadao Ando, where daylight enters through a cross cut into the wall.")
		case "/offtopic":
			page("Shoes", "A shop selling shoes named after the light.")
		case "/refused":
			http.Error(w, "Forbidden", http.StatusForbidden)
		case "/video":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<!doctype html><html><head><title>A video</title></head><body><script>play()</script></body></html>`))
		case "/broken":
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		case "/feed.xml":
			w.Header().Set("Content-Type", "application/rss+xml")
			_, _ = w.Write([]byte(`<?xml version="1.0"?><rss version="2.0"><channel><title>Architecture Weekly</title>
<item><title>A visit to Tadao Ando's chapel</title><link>` + server.URL + `/review</link></item>
<item><title>A new library in Oslo</title><link>` + server.URL + `/oslo</link></item>
</channel></rss>`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server.URL
}

// braveAPI answers each query with the addresses given for it, and
// records the queries it was asked.
type braveAPI struct {
	url     string
	mu      sync.Mutex
	asked   []url.Values
	answers map[string][]string
	down    bool
}

func newBraveAPI(t *testing.T, answers map[string][]string) *braveAPI {
	t.Helper()
	api := &braveAPI{answers: answers}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Subscription-Token") != "brave-key" {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte(`{"type":"ErrorResponse","error":{"code":"SUBSCRIPTION_TOKEN_INVALID","detail":"The key is not valid."}}`))
			return
		}
		api.mu.Lock()
		api.asked = append(api.asked, r.URL.Query())
		down := api.down
		api.mu.Unlock()
		if down {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		var results []map[string]string
		for _, u := range api.answers[r.URL.Query().Get("q")] {
			results = append(results, map[string]string{"title": "A page", "url": u, "description": "…"})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"type": "search", "web": map[string]any{"type": "search", "results": results}})
	}))
	t.Cleanup(server.Close)
	api.url = server.URL
	return api
}

// judgingModelAPI drafts every page as being about entry 1, except pages
// whose address has "offtopic" in it, which it finds about nothing in the
// catalog, and "newwork", which it finds about a work the catalog lacks.
func judgingModelAPI(t *testing.T) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Messages []struct{ Content string } `json:"messages"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&request))
		answer := map[string]any{
			"entry_id": 1, "confidence": "high", "title": "Church of the Light",
			"annotation": "How daylight enters the chapel.", "excerpt": "daylight enters through a cross cut into the wall",
			"reason": "The page names the chapel in Ibaraki.",
		}
		page := request.Messages[len(request.Messages)-1].Content
		if strings.Contains(request.Messages[0].Content, "Write a précis") {
			answer = map[string]any{
				"precis": "**Agreed:** The chapel in Ibaraki was completed in 1989 [1][2].\n\n**Disagreements:** The entry gives 1988 [1].\n\n**Missing:** Its other name, Ibaraki Kasugaoka Church [2].",
				"status": "built",
				"corrections": []any{
					map[string]any{"field": "year", "value": 1989, "reason": "Both pages give 1989.", "sources": []int{1, 2}},
					map[string]any{"field": "architect", "value": "Ando", "reason": "Not a field.", "sources": []int{1}},
					map[string]any{"field": "type", "value": "", "reason": "Empty.", "sources": []int{9}},
				},
			}
		}
		if strings.Contains(request.Messages[0].Content, "Redraft the annotation") {
			annotation := "How daylight enters the chapel."
			if strings.Contains(page, "renovated") {
				annotation = "How daylight enters the chapel, renovated in 2026."
			}
			answer = map[string]any{"annotation": annotation}
		}
		if strings.Contains(request.Messages[0].Content, "You write the post") {
			// It cites the first page it was given, and a page it made up.
			first := regexp.MustCompile(`\nURL: (\S+)`).FindStringSubmatch(page)[1]
			post := "The chapel in Ibaraki was [completed in 1989](" + first + ").\n\nDaylight enters through [a cross](https://made-up.example/page)."
			if strings.Contains(page, "Instruction: shorter") {
				post = "A chapel [of 1989](" + first + ")."
			}
			answer = map[string]any{"post": post}
		}
		if strings.Contains(page, "/newwork") {
			answer = map[string]any{"entry_id": nil, "confidence": "medium", "title": "Water Temple",
				"annotation": "The temple under a lotus pond.", "excerpt": "", "reason": "No entry fits.",
				"new_entry": map[string]any{"title": "Water Temple", "year": 1991, "type": "temple", "aliases": []string{"本福寺水御堂"}}}
		}
		if strings.Contains(page, "/offtopic") {
			answer = map[string]any{"entry_id": nil, "new_entry": nil, "confidence": "high", "title": "Shoes",
				"annotation": "", "excerpt": "", "reason": "The page is about a shoe shop."}
		}
		content, err := json.Marshal(answer)
		require.NoError(t, err)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": string(content)}}},
			"usage":   map[string]any{"prompt_tokens": 1000, "completion_tokens": 100},
		})
	}))
	t.Cleanup(server.Close)
	return server.URL
}

// clock is a test's time, which it can move on.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// searching runs a dev portal with the given search, monitoring and
// finding settings, and the worker that a test drives.
func searching(t *testing.T, settings string, now *clock) (*testPortal, *submit.Worker) {
	t.Helper()
	db, err := store.Open(":memory:", now.Now)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	portal, err := config.Parse([]byte(`{"title": "Tadao Ando", "scope": "The work of Tadao Ando",
		"model": {"base_url": "` + judgingModelAPI(t) + `", "name": "deepseek-v4-1-flash-1017", "input_price": 0.5, "output_price": 2},
		` + settings + `}`))
	require.NoError(t, err)
	drafter, err := draft.New(portal, "test-key", db)
	require.NoError(t, err)
	brave, err := search.NewBrave(portal, "brave-key", db)
	require.NoError(t, err)
	worker := &submit.Worker{
		Store: db,
		Fetcher: fetch.New(fetch.Options{
			UserAgent: "MiniPortals/1 (test)", MaxBytes: 1 << 20, Timeout: 5 * time.Second, AllowPrivate: true,
			Now: now.Now,
		}),
		Drafter: drafter,
	}
	worker.Monitor = monitor.New(db, worker.Fetcher, brave, portal)
	worker.Researcher = research.New(db, worker.Fetcher, drafter, portal.Scope)
	if portal.Monitoring != nil {
		worker.MonitorEvery = time.Duration(portal.Monitoring.EveryHours) * time.Hour
	}
	p := newPortal(t, db, Config{DevUser: "curator", Drafting: true, Currency: "USD",
		MonthlyBudget: 1_000_000, Monitoring: portal.Monitoring, Finding: portal.Finding != nil, SkipSites: skipSites(portal),
		MonitoringBudget: int64(portal.Budget.Monitoring * 1e6),
		Researching:      true, ResearchCost: worker.Researcher.MaxCost(), PostCost: worker.Researcher.MaxPostCost(),
		AnnotationCost: worker.Researcher.MaxAnnotationCost(), CurationBudget: int64(portal.Budget.Curation * 1e6)})
	return p, worker
}

func searchOnce(t *testing.T, worker *submit.Worker) {
	t.Helper()
	worked, err := worker.SearchNext(context.Background())
	require.NoError(t, err)
	require.True(t, worked)
}

// drainSubmissions drafts every queued page.
func drainSubmissions(t *testing.T, worker *submit.Worker) {
	t.Helper()
	for {
		worked, err := worker.ProcessNext(context.Background())
		require.NoError(t, err)
		if !worked {
			return
		}
	}
}

func TestFindSourcesSearchesForAnEntrysNames(t *testing.T) {
	site := foundSite(t)
	brave := newBraveAPI(t, map[string][]string{
		"Church of the Light Tadao Ando": {site + "/church?utm_source=brave", site + "/known", site + "/offtopic#top"},
		"光の教会 安藤忠雄":                      {site + "/church#map", site + "/newwork"},
	})
	p, worker := searching(t, `"budget": {"currency": "USD", "monthly": 1},
		"search": {"provider": "brave", "price_per_query": 0.005, "endpoint": "`+brave.url+`"},
		"finding": {"names": 2, "context": {"en": "Tadao Ando", "ja": "安藤忠雄"}}`, &clock{now: testNow})

	church := p.createEntry("Church of the Light", 1989)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/entries/"+itoa(church), url.Values{
		"title": {"Church of the Light"}, "year": {"1989"}, "aliases": {"光の教会\nIbaraki Kasugaoka Church"},
	}).status)
	// A page already linked is not proposed again.
	require.Equal(t, http.StatusSeeOther, p.post("/curate/entries/"+itoa(church)+"/links", url.Values{"url": {site + "/known"}}).status)

	page := p.get("/curate/entries/" + itoa(church))
	assert.Contains(t, page.body, `action="/curate/entries/`+itoa(church)+`/find-sources"`)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/entries/"+itoa(church)+"/find-sources", nil).status)
	assert.Contains(t, p.get("/curate/entries/"+itoa(church)).body, "Waiting to search.")
	again := p.post("/curate/entries/"+itoa(church)+"/find-sources", nil)
	assert.Equal(t, http.StatusBadRequest, again.status)
	assert.Contains(t, again.body, "looking for this entry&#39;s sources already")

	searchOnce(t, worker)
	require.Len(t, brave.asked, 2)
	assert.Equal(t, "Church of the Light Tadao Ando", brave.asked[0].Get("q"))
	assert.Empty(t, brave.asked[0].Get("search_lang"))
	// A Japanese name is searched for in Japanese, in Japan.
	assert.Equal(t, "光の教会 安藤忠雄", brave.asked[1].Get("q"))
	assert.Equal(t, "ja", brave.asked[1].Get("search_lang"))
	assert.Equal(t, "JP", brave.asked[1].Get("country"))
	assert.Equal(t, "10", brave.asked[1].Get("count"))

	// The church was found twice, and the linked page is known: two new
	// pages wait to be read.
	inbox := p.get("/curate")
	assert.Contains(t, inbox.body, "Being read")
	assert.Contains(t, inbox.body, html.EscapeString(`Found by search "Church of the Light Tadao Ando".`))
	drainSubmissions(t, worker)

	proposals, err := p.store.PendingProposals(context.Background())
	require.NoError(t, err)
	require.Len(t, proposals, 1)
	assert.Equal(t, site+"/church", proposals[0].URL)
	assert.Equal(t, church, proposals[0].EntryID)
	assert.Equal(t, `search "Church of the Light Tadao Ando"`, proposals[0].FoundBy)
	// A page about a work the catalog lacks proposes it.
	newEntries := p.get("/curate/new-entries").body
	assert.Contains(t, newEntries, "Water Temple")
	assert.Contains(t, newEntries, html.EscapeString(`Found by search "光の教会 安藤忠雄".`))
	inbox = p.get("/curate")
	assert.NotContains(t, inbox.body, "Being read")
	assert.NotContains(t, inbox.body, "/offtopic")
	assert.Contains(t, inbox.body, html.EscapeString(`Found by search "Church of the Light Tadao Ando".`))

	page = p.get("/curate/entries/" + itoa(church))
	assert.Contains(t, page.body, "2 searches found 4 pages, of which 3 were new and queued for drafting; 1 of those was off topic.")

	// Searching and drafting what was found are paid from the monitoring
	// budget: two queries and three drafts.
	spent, err := p.store.MonthSpent(context.Background(), store.MonitoringPurposes...)
	require.NoError(t, err)
	assert.Equal(t, int64(2*5000+3*700), spent)

	// Searching again finds nothing new: the church and the temple wait
	// for review and the shop was judged already.
	require.Equal(t, http.StatusSeeOther, p.post("/curate/entries/"+itoa(church)+"/find-sources", nil).status)
	searchOnce(t, worker)
	worked, err := worker.ProcessNext(context.Background())
	require.NoError(t, err)
	assert.False(t, worked)
	assert.Contains(t, p.get("/curate/entries/"+itoa(church)).body, "of which 0 were new")

	// A curator may still submit the page drafting judged off topic.
	assert.Equal(t, http.StatusSeeOther, p.post("/curate/submissions", url.Values{"url": {site + "/offtopic"}}).status)
}

func TestMonitoringSearchesAndReadsFeedsOnSchedule(t *testing.T) {
	site := foundSite(t)
	brave := newBraveAPI(t, map[string][]string{"Tadao Ando": {site + "/church"}})
	now := &clock{now: testNow}
	p, worker := searching(t, `"budget": {"currency": "USD", "monthly": 1},
		"search": {"provider": "brave", "price_per_query": 0.005, "endpoint": "`+brave.url+`"},
		"monitoring": {"every_hours": 24, "freshness": "pw",
			"queries": [{"query": "Tadao Ando"}], "feeds": [{"url": "`+site+`/feed.xml", "match": ["ando"]}]}`, now)
	p.createEntry("Church of the Light", 1989)

	page := p.get("/curate/monitoring")
	assert.Equal(t, http.StatusOK, page.status)
	assert.Contains(t, page.body, `<a href="/curate/monitoring">Monitoring</a>`)
	assert.Contains(t, page.body, "Every 24 hours")
	assert.Contains(t, page.body, "only items naming ando")
	assert.Contains(t, page.body, "The portal has not looked yet.")
	assert.Contains(t, page.body, "USD 0.0000 of USD 0.5000")

	ctx := context.Background()
	queued, err := p.store.QueueMonitorIfDue(ctx, worker.MonitorEvery)
	require.NoError(t, err)
	assert.True(t, queued)
	searchOnce(t, worker)
	require.Len(t, brave.asked, 1)
	assert.Equal(t, "pw", brave.asked[0].Get("freshness"))
	drainSubmissions(t, worker)

	// The search found the church and the feed its review; the feed's
	// other item names no match.
	proposals, err := p.store.PendingProposals(ctx)
	require.NoError(t, err)
	require.Len(t, proposals, 2)
	assert.Equal(t, site+"/church", proposals[0].URL)
	assert.Equal(t, site+"/review", proposals[1].URL)
	assert.Equal(t, `feed "Architecture Weekly"`, proposals[1].FoundBy)
	assert.Contains(t, p.get("/curate/monitoring").body, "2 searches found 2 pages, of which 2 were new and queued for drafting.")
	assert.Contains(t, p.get("/curate").body, html.EscapeString(`Found by feed "Architecture Weekly".`))

	// The next run is due a day later.
	now.Advance(23 * time.Hour)
	queued, err = p.store.QueueMonitorIfDue(ctx, worker.MonitorEvery)
	require.NoError(t, err)
	assert.False(t, queued)
	now.Advance(time.Hour)
	queued, err = p.store.QueueMonitorIfDue(ctx, worker.MonitorEvery)
	require.NoError(t, err)
	assert.True(t, queued)

	// A curator need not wait, but one run at a time is enough.
	searchOnce(t, worker)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/monitoring", nil).status)
	again := p.post("/curate/monitoring", nil)
	assert.Equal(t, http.StatusBadRequest, again.status)
	assert.Contains(t, again.body, "The portal is looking already.")
	searchOnce(t, worker)
	assert.Len(t, brave.asked, 3)
}

func TestEverySearchAndFeedGetsATurn(t *testing.T) {
	site := foundSite(t)
	brave := newBraveAPI(t, map[string][]string{
		"Tadao Ando": {site + "/church", site + "/known", site + "/offtopic"},
		"安藤忠雄":       {site + "/newwork"},
	})
	p, worker := searching(t, `"budget": {"currency": "USD", "monthly": 1},
		"search": {"provider": "brave", "price_per_query": 0.005, "endpoint": "`+brave.url+`"},
		"monitoring": {"max_new": 3, "queries": [{"query": "Tadao Ando"}, {"query": "安藤忠雄"}],
			"feeds": [{"url": "`+site+`/feed.xml", "match": ["ando"]}]}`, &clock{now: testNow})
	require.Equal(t, http.StatusSeeOther, p.post("/curate/monitoring", nil).status)
	searchOnce(t, worker)

	// The first query's best result, then the second query's, then the
	// feed's: not the first query's three.
	subs, err := p.store.OpenSubmissions(context.Background())
	require.NoError(t, err)
	var queued []string
	for _, sub := range subs {
		queued = append(queued, strings.TrimPrefix(sub.URL, site))
	}
	assert.Equal(t, []string{"/church", "/newwork", "/review"}, queued)
}

func TestFoundPagesThatCannotBeReadStayOutOfTheInbox(t *testing.T) {
	site := foundSite(t)
	brave := newBraveAPI(t, map[string][]string{"Tadao Ando": {site + "/refused", site + "/video", site + "/broken"}})
	p, worker := searching(t, `"budget": {"currency": "USD", "monthly": 1},
		"search": {"provider": "brave", "price_per_query": 0.005, "endpoint": "`+brave.url+`"},
		"monitoring": {"queries": [{"query": "Tadao Ando"}]}`, &clock{now: testNow})
	ctx := context.Background()
	require.Equal(t, http.StatusSeeOther, p.post("/curate/monitoring", nil).status)
	searchOnce(t, worker)
	drainSubmissions(t, worker)

	// None waits in the inbox; the monitoring page counts and lists them.
	subs, err := p.store.OpenSubmissions(ctx)
	require.NoError(t, err)
	assert.Empty(t, subs)
	assert.NotContains(t, p.get("/curate").body, site)
	page := p.get("/curate/monitoring").body
	assert.Contains(t, page, "of which 3 were new and queued for drafting; 3 could not be read.")
	assert.Contains(t, page, "Pages it could not read")
	assert.Contains(t, page, "the page answered 403 Forbidden.")
	assert.Contains(t, page, "the page has no readable text.")
	assert.Contains(t, page, "the page answered 500 Internal Server Error.")

	// The next run leaves out the pages that reading again would not mend,
	// and tries the broken one again.
	require.Equal(t, http.StatusSeeOther, p.post("/curate/monitoring", nil).status)
	searchOnce(t, worker)
	subs, err = p.store.OpenSubmissions(ctx)
	require.NoError(t, err)
	require.Len(t, subs, 1)
	assert.Equal(t, site+"/broken", subs[0].URL)

	// A curator may still submit one, and sees for themself why it fails.
	require.Equal(t, http.StatusSeeOther, p.post("/curate/submissions", url.Values{"url": {site + "/refused"}}).status)
	drainSubmissions(t, worker)
	subs, err = p.store.OpenSubmissions(ctx)
	require.NoError(t, err)
	require.Len(t, subs, 1)
	assert.Equal(t, site+"/refused", subs[0].URL)
	assert.Equal(t, "failed", subs[0].State)
	assert.Equal(t, "the page answered 403 Forbidden", subs[0].Error)
}

func TestResultsFromSkippedSitesAreLeftOut(t *testing.T) {
	site := foundSite(t)
	brave := newBraveAPI(t, map[string][]string{"Tadao Ando": {
		"https://www.youtube.com/watch?v=abc", site + "/church", "https://youtu.be/abc",
	}})
	p, worker := searching(t, `"budget": {"currency": "USD", "monthly": 1},
		"search": {"provider": "brave", "price_per_query": 0.005, "endpoint": "`+brave.url+`", "skip_sites": ["youtube.com", "youtu.be"]},
		"monitoring": {"queries": [{"query": "Tadao Ando"}]}`, &clock{now: testNow})
	p.createEntry("Church of the Light", 1989)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/monitoring", nil).status)
	searchOnce(t, worker)

	page := p.get("/curate/monitoring").body
	assert.Contains(t, page, "Results from youtube.com, youtu.be are left out.")
	assert.Contains(t, page, "1 search found 1 page, of which 1 was new and queued for drafting.")
	subs, err := p.store.OpenSubmissions(context.Background())
	require.NoError(t, err)
	require.Len(t, subs, 1)
	assert.Equal(t, site+"/church", subs[0].URL)
}

func TestFeedsAreReadWhenSearchingFails(t *testing.T) {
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
	page := p.get("/curate/monitoring").body
	assert.Contains(t, page, "1 search found 1 page, of which 1 was new and queued for drafting. "+
		html.EscapeString(`The search "Tadao Ando": Brave answered 503 Service Unavailable.`))
	drainSubmissions(t, worker)
	proposals, err := p.store.PendingProposals(context.Background())
	require.NoError(t, err)
	require.Len(t, proposals, 1)
	assert.Equal(t, site+"/review", proposals[0].URL)

	// A failed query costs nothing.
	spent, err := p.store.MonthSpent(context.Background(), store.PurposeSearch)
	require.NoError(t, err)
	assert.Zero(t, spent)
}

func TestARunFailsWhenNothingCouldBeRead(t *testing.T) {
	brave := newBraveAPI(t, nil)
	brave.down = true
	p, worker := searching(t, `"budget": {"currency": "USD", "monthly": 1},
		"search": {"provider": "brave", "price_per_query": 0.005, "endpoint": "`+brave.url+`"},
		"monitoring": {"queries": [{"query": "Tadao Ando"}]}`, &clock{now: testNow})
	require.Equal(t, http.StatusSeeOther, p.post("/curate/monitoring", nil).status)
	searchOnce(t, worker)
	assert.Contains(t, p.get("/curate/monitoring").body,
		"Failed on 19 December 2026: "+html.EscapeString(`The search "Tadao Ando": Brave answered 503 Service Unavailable.`))
}

func TestMonitoringStaysWithinItsBudget(t *testing.T) {
	site := foundSite(t)
	brave := newBraveAPI(t, map[string][]string{
		"Church of the Light": {site + "/church"},
		"Chapel of the Light": {site + "/review"},
	})
	p, worker := searching(t, `"budget": {"currency": "USD", "monthly": 1, "monitoring": 0.006},
		"search": {"provider": "brave", "price_per_query": 0.005, "endpoint": "`+brave.url+`"},
		"finding": {}`, &clock{now: testNow})
	church := p.createEntry("Church of the Light", 1989)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/entries/"+itoa(church), url.Values{
		"title": {"Church of the Light"}, "aliases": {"Chapel of the Light"},
	}).status)

	// The first query fits the monitoring budget, the second would not.
	require.Equal(t, http.StatusSeeOther, p.post("/curate/entries/"+itoa(church)+"/find-sources", nil).status)
	searchOnce(t, worker)
	assert.Len(t, brave.asked, 1)
	assert.Contains(t, p.get("/curate/entries/"+itoa(church)).body,
		"1 search found 1 page, of which 1 was new and queued for drafting. Paused: searching more would go over this month&#39;s monitoring budget.")

	// Nor does drafting what it found fit; it waits for the curator.
	drainSubmissions(t, worker)
	inbox := p.get("/curate")
	assert.Contains(t, inbox.body, "Paused: drafting it would go over this month&#39;s budget for monitoring.")

	// Dismissed, the page is not queued when it is found again.
	ctx := context.Background()
	subs, err := p.store.OpenSubmissions(ctx)
	require.NoError(t, err)
	require.Len(t, subs, 1)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/submissions/"+itoa(subs[0].ID)+"/dismiss", nil).status)
	runs, err := p.store.SearchRuns(ctx, store.SearchFind, church, 1)
	require.NoError(t, err)
	require.Len(t, runs, 1)
	queued, err := p.store.QueueFound(ctx, runs[0].ID, []store.Found{{URL: site + "/church", FoundBy: `search "Church of the Light"`}}, 10)
	require.NoError(t, err)
	assert.Zero(t, queued)

	// The rest of the budget is still there for what a curator submits.
	require.Equal(t, http.StatusSeeOther, p.post("/curate/submissions", url.Values{"url": {site + "/known"}}).status)
	drainSubmissions(t, worker)
	proposals, err := p.store.PendingProposals(context.Background())
	require.NoError(t, err)
	require.Len(t, proposals, 1)
	assert.Empty(t, proposals[0].FoundBy)
}

func TestSearchPagesNeedTheirSettings(t *testing.T) {
	p := newDevPortal(t)
	church := p.createEntry("Church of the Light", 1989)
	assert.Equal(t, http.StatusNotFound, p.get("/curate/monitoring").status)
	assert.Equal(t, http.StatusNotFound, p.post("/curate/monitoring", nil).status)
	assert.Equal(t, http.StatusNotFound, p.post("/curate/entries/"+itoa(church)+"/find-sources", nil).status)
	page := p.get("/curate/entries/" + itoa(church))
	assert.NotContains(t, page.body, "Find sources")
	assert.NotContains(t, page.body, "/curate/monitoring")
}

func skipSites(portal config.Portal) []string {
	if portal.Search == nil {
		return nil
	}
	return portal.Search.SkipSites
}
