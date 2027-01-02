package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/config"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/draft"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/fetch"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/seed"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/submit"
)

// wikidata answers every query with two of Ando's works.
func wikidata(t *testing.T) string {
	t.Helper()
	row := func(item string, values map[string]string) map[string]any {
		r := map[string]any{"item": map[string]string{"value": "http://www.wikidata.org/entity/" + item}}
		for k, v := range values {
			r[k] = map[string]string{"value": v}
		}
		return r
	}
	rows := []map[string]any{
		row("Q1655766", map[string]string{"label": "Church of the Light", "labelLang": "en"}),
		row("Q1655766", map[string]string{"label": "茨木春日丘教会", "labelLang": "ja"}),
		row("Q1655766", map[string]string{"alias": "光の教会"}),
		row("Q1655766", map[string]string{"type": "church building"}),
		row("Q1655766", map[string]string{"inception": "1989-01-01T00:00:00Z"}),
		row("Q1655766", map[string]string{"image": "http://commons.wikimedia.org/wiki/Special:FilePath/Church%20of%20Light.JPG"}),
		row("Q1655766", map[string]string{"article": "https://en.wikipedia.org/wiki/Church_of_the_Light", "articleLang": "en"}),
		row("Q1655766", map[string]string{"coordinates": "Point(135.5372 34.8186)"}),
		row("Q11483668", map[string]string{"label": "Akita Museum of Art", "labelLang": "en"}),
		row("Q11483668", map[string]string{"opening": "2013-09-28T00:00:00Z"}),
	}
	allRows := rows
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/sparql-results+json")
		rows := rows
		query := r.PostFormValue("query")
		switch asked := func(item string) bool { return strings.Contains(query, "wd:"+item+" ") }; {
		case strings.Contains(query, "VALUES ?item") && strings.Contains(query, "rdfs:label"):
			// The details of the items asked for. Q999 is the item of a
			// category about the museum.
			rows = nil
			for _, item := range []string{"Q1655766", "Q11483668"} {
				for _, known := range allRows {
					if asked(item) && known["item"].(map[string]string)["value"] == "http://www.wikidata.org/entity/"+item {
						rows = append(rows, known)
					}
				}
			}
			if asked("Q999") {
				rows = append(rows, row("Q999", map[string]string{"label": "Category:Akita Museum of Art", "labelLang": "en"}),
					row("Q999", map[string]string{"topic": "http://www.wikidata.org/entity/Q11483668"}))
			}
		case strings.Contains(query, "VALUES ?item"):
			// Only where the items asked for are.
			rows = nil
			for item, point := range map[string]string{"Q1655766": "Point(135.5372 34.8186)", "Q11483668": "Point(140.1233 39.7178)"} {
				if asked(item) {
					rows = append(rows, row(item, map[string]string{"coordinates": point}))
				}
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": map[string]any{"bindings": rows}})
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func seeding(t *testing.T) (*testPortal, *submit.Worker) {
	t.Helper()
	db := openStore(t)
	worker := &submit.Worker{Store: db, Seeder: seed.New(config.Wikidata{
		Property: "P84", Item: "Q208220", Languages: []string{"en", "ja"}, Endpoint: wikidata(t),
	}, "MiniPortals/1 (test)")}
	return newPortal(t, db, Config{DevUser: "curator", Seeding: true}), worker
}

func seedOnce(t *testing.T, worker *submit.Worker) {
	t.Helper()
	worked, err := worker.SeedNext(context.Background())
	require.NoError(t, err)
	require.True(t, worked)
}

func entryProposalID(t *testing.T, db *store.Store, title string) string {
	t.Helper()
	proposals, err := db.PendingEntryProposals(context.Background())
	require.NoError(t, err)
	for _, p := range proposals {
		if p.Title == title {
			return strconv.FormatInt(p.ID, 10)
		}
	}
	t.Fatalf("no pending proposal for %q", title)
	return ""
}

func TestCuratorSeedsTheCatalogFromWikidata(t *testing.T) {
	p, worker := seeding(t)

	page := p.get("/curate/new-entries")
	assert.Contains(t, page.body, "Propose works from Wikidata")
	assert.Contains(t, page.body, "No new entries wait for review.")

	require.Equal(t, http.StatusSeeOther, p.post("/curate/seed", nil).status)
	assert.Contains(t, p.get("/curate/new-entries").body, "Waiting to ask Wikidata.")
	// A second request waits for the first.
	assert.Equal(t, http.StatusBadRequest, p.post("/curate/seed", nil).status)

	seedOnce(t, worker)
	page = p.get("/curate/new-entries")
	assert.Contains(t, page.body, "found 2 works in Wikidata: 2 new, proposed below, and 0 known already.")
	assert.Contains(t, page.body, "New entries (2)")
	assert.Contains(t, page.body, `href="https://www.wikidata.org/wiki/Q1655766"`)
	assert.Contains(t, page.body, "茨木春日丘教会\n光の教会")

	assert.Contains(t, page.body, "34.8186, 135.5372</textarea>")

	// The curator corrects the year and keeps the Wikipedia article as the
	// first link.
	church := entryProposalID(t, p.store, "Church of the Light")
	res := p.post("/curate/entry-proposals/"+church+"/approve", url.Values{
		"title": {"Church of the Light"}, "aliases": {"光の教会\n茨木春日丘教会"}, "type": {"chapel"}, "year": {"1989"},
		"locations": {"34.8186, 135.5372"}, "url": {"https://en.wikipedia.org/wiki/Church_of_the_Light"}, "link_title": {"Church of the Light – Wikipedia"},
		"annotation": {"The encyclopaedia's account of the chapel."}, "commons_image": {"on"},
	})
	require.Equal(t, http.StatusSeeOther, res.status)
	akita := entryProposalID(t, p.store, "Akita Museum of Art")
	require.Equal(t, http.StatusSeeOther, p.post("/curate/entry-proposals/"+akita+"/reject", nil).status)

	entry := p.follow("/works/1")
	assert.Equal(t, http.StatusOK, entry.status)
	assert.Contains(t, entry.body, `<span lang="ja">光の教会</span>`)
	assert.Contains(t, entry.body, "chapel")
	assert.Contains(t, entry.body, `href="https://en.wikipedia.org/wiki/Church_of_the_Light"`)
	assert.Contains(t, entry.body, "The encyclopaedia&#39;s account of the chapel.")
	entries, err := p.store.Entries(context.Background())
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "Q1655766", entries[0].Wikidata)
	assert.Equal(t, []store.Location{{Latitude: 34.8186, Longitude: 135.5372}}, entries[0].Locations)
	// Its picture on Wikimedia Commons is to be looked at; the Wikipedia
	// page was not asked for.
	imports, err := p.store.ImageImports(context.Background(), entries[0].ID, 5)
	require.NoError(t, err)
	require.Len(t, imports, 1)
	assert.Equal(t, "https://commons.wikimedia.org/wiki/File:Church_of_Light.JPG", imports[0].URL)

	// Seeding again proposes neither the approved nor the rejected work,
	// and says so.
	require.Equal(t, http.StatusSeeOther, p.post("/curate/seed", nil).status)
	seedOnce(t, worker)
	page = p.get("/curate/new-entries")
	assert.Contains(t, page.body, "found 2 works in Wikidata, none of them new.")
	assert.Contains(t, page.body, "No new entries wait for review.")

	// The approved link is a reviewed source now.
	again := p.post("/curate/submissions", url.Values{"url": {"https://en.wikipedia.org/wiki/Church_of_the_Light"}})
	assert.Equal(t, http.StatusBadRequest, again.status)
}

func TestPortalsWithoutSeedSettingsDoNotOfferSeeding(t *testing.T) {
	p := newDevPortal(t)
	assert.NotContains(t, p.get("/curate/new-entries").body, "Propose works from Wikidata")
	assert.Equal(t, http.StatusNotFound, p.post("/curate/seed", nil).status)
}

// A model that finds no entry for an on-topic page proposes one.
func TestADraftThatFitsNoEntryProposesOne(t *testing.T) {
	site := articleSite(t)
	models := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		content, err := json.Marshal(map[string]any{
			"entry_id":   nil,
			"new_entry":  map[string]any{"title": "Church of the Light", "year": "1989", "type": "chapel", "aliases": []string{"光の教会"}},
			"confidence": "high",
			"title":      "Church of the Light",
			"annotation": "How daylight enters the chapel through the cross cut into its wall.",
			"excerpt":    "A cross is cut into the concrete wall behind the altar",
			"reason":     "The page is about the chapel, which the catalog lacks.",
		})
		require.NoError(t, err)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": string(content)}}},
			"usage":   map[string]any{"prompt_tokens": 1000, "completion_tokens": 100},
		})
	}))
	t.Cleanup(models.Close)

	db := openStore(t)
	portal, err := config.Parse([]byte(`{"title": "Tadao Ando", "scope": "The work of Tadao Ando",
		"model": {"base_url": "` + models.URL + `", "name": "deepseek-v4-1-flash-1017", "input_price": 0.5, "output_price": 2},
		"budget": {"monthly": 1}}`))
	require.NoError(t, err)
	drafter, err := draft.New(portal, "test-key", db)
	require.NoError(t, err)
	worker := &submit.Worker{Store: db, Drafter: drafter, Fetcher: fetch.New(fetch.Options{
		UserAgent: "MiniPortals/1 (test)", MaxBytes: 1 << 20, Timeout: 5 * time.Second, AllowPrivate: true,
	})}
	p := newPortal(t, db, Config{DevUser: "curator", Drafting: true, Currency: "USD", MonthlyBudget: 1_000_000})
	p.createEntry("Azuma House", 1976)

	require.Equal(t, http.StatusSeeOther, p.post("/curate/submissions", url.Values{"url": {site + "/church"}}).status)
	work(t, worker)

	inbox := p.get("/curate")
	assert.Contains(t, inbox.body, "No proposals wait for review.")
	assert.Contains(t, inbox.body, "New entries (1)")
	page := p.get("/curate/new-entries")
	assert.Contains(t, page.body, "which fits no entry")
	assert.Contains(t, page.body, "Confidence: high.")
	assert.Contains(t, page.body, `value="1989"`)
	assert.Contains(t, page.body, `value="`+site+`/church"`)
	// The page cannot be submitted again while its proposal waits.
	assert.Equal(t, http.StatusBadRequest, p.post("/curate/submissions", url.Values{"url": {site + "/church"}}).status)

	id := entryProposalID(t, db, "Church of the Light")
	require.Equal(t, http.StatusSeeOther, p.post("/curate/entry-proposals/"+id+"/approve", url.Values{
		"title": {"Church of the Light"}, "aliases": {"光の教会"}, "type": {"chapel"}, "year": {"1989"},
		"url": {site + "/church"}, "link_title": {"Church of the Light"},
		"annotation": {"How daylight enters the chapel through the cross cut into its wall."},
	}).status)
	public := p.follow("/works/2")
	assert.Contains(t, public.body, "Church of the Light")
	assert.Contains(t, public.body, `href="`+site+`/church"`)
	assert.Contains(t, public.body, "How daylight enters the chapel")
}

func TestCuratorEditsAnEntrysOtherNames(t *testing.T) {
	p := newDevPortal(t)
	id := p.createEntry("Row House in Sumiyoshi", 1976)
	path := "/curate/entries/" + strconv.FormatInt(id, 10)
	res := p.post(path, url.Values{"title": {"Row House in Sumiyoshi"}, "type": {"house"}, "year": {"1976"},
		"aliases": {"Azuma House\n住吉の長屋\n\nazuma house\nRow House in Sumiyoshi"}})
	require.Equal(t, http.StatusSeeOther, res.status)
	assert.Contains(t, p.get(path).body, "Azuma House\n住吉の長屋</textarea>")
	public := p.follow("/works/" + strconv.FormatInt(id, 10))
	assert.Contains(t, public.body, `<span>Azuma House</span> · <span lang="ja">住吉の長屋</span>`)
}
