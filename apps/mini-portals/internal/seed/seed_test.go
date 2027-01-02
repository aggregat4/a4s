package seed

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/config"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
)

// Row builds one result row of the union query, as Wikidata answers it.
func Row(item string, values map[string]string) map[string]any {
	row := map[string]any{"item": map[string]string{"type": "uri", "value": "http://www.wikidata.org/entity/" + item}}
	for key, value := range values {
		row[key] = map[string]string{"value": value}
	}
	return row
}

// FakeWikidata answers every query with rows, and keeps the last query.
func FakeWikidata(t *testing.T, rows []map[string]any) (string, *string) {
	t.Helper()
	var query string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, "application/sparql-results+json", r.Header.Get("Accept"))
		require.Contains(t, r.UserAgent(), "MiniPortals")
		query = r.PostFormValue("query")
		w.Header().Set("Content-Type", "application/sparql-results+json")
		_ = json.NewEncoder(w).Encode(map[string]any{"results": map[string]any{"bindings": rows}})
	}))
	t.Cleanup(server.Close)
	return server.URL, &query
}

// AndoRows are a few of Tadao Ando's works as Wikidata describes them.
var AndoRows = []map[string]any{
	Row("Q1655766", map[string]string{"label": "Church of the Light", "labelLang": "en"}),
	Row("Q1655766", map[string]string{"label": "茨木春日丘教会", "labelLang": "ja"}),
	Row("Q1655766", map[string]string{"alias": "光の教会"}),
	Row("Q1655766", map[string]string{"alias": "Church of the Light"}),
	Row("Q1655766", map[string]string{"type": "church building"}),
	Row("Q1655766", map[string]string{"inception": "1989-01-01T00:00:00Z"}),
	Row("Q1655766", map[string]string{"image": "http://commons.wikimedia.org/wiki/Special:FilePath/Ibaraki%20Kasugaoka%20Church%20Outside.JPG"}),
	Row("Q1655766", map[string]string{"image": "http://commons.wikimedia.org/wiki/Special:FilePath/Church%20of%20Light.JPG"}),
	Row("Q1655766", map[string]string{"article": "https://ja.wikipedia.org/wiki/%E8%8C%A8%E6%9C%A8%E6%98%A5%E6%97%A5%E4%B8%98%E6%95%99%E4%BC%9A", "articleLang": "ja"}),
	Row("Q1655766", map[string]string{"article": "https://en.wikipedia.org/wiki/Church_of_the_Light", "articleLang": "en"}),
	// Two sources for one place, and none of them on the Moon.
	Row("Q1655766", map[string]string{"coordinates": "Point(135.5372 34.8186)"}),
	Row("Q1655766", map[string]string{"coordinates": "Point(135.5375 34.8189)"}),
	Row("Q1655766", map[string]string{"coordinates": "<http://www.wikidata.org/entity/Q405> Point(23.47 0.67)"}),
	// The museum was founded long before Ando's building opened.
	Row("Q11483668", map[string]string{"label": "Akita Museum of Art", "labelLang": "en"}),
	Row("Q11483668", map[string]string{"inception": "1967-05-01T00:00:00Z"}),
	Row("Q11483668", map[string]string{"opening": "2013-09-28T00:00:00Z"}),
	Row("Q11483668", map[string]string{"type": "art museum"}),
	// Two places, a city apart.
	Row("Q11483668", map[string]string{"coordinates": "Point(140.1233 39.7178)"}),
	Row("Q11483668", map[string]string{"coordinates": "Point(135.1 34.7)"}),
	// Only a Japanese name, and no date.
	Row("Q11665348", map[string]string{"label": "風の教会", "labelLang": "ja"}),
	// No name in the portal's languages.
	Row("Q121056332", map[string]string{"type": "laboratory"}),
}

var ando = config.Wikidata{Property: "P84", Item: "Q208220", Languages: []string{"en", "ja"}}

func TestProposalsFromWikidata(t *testing.T) {
	endpoint, query := FakeWikidata(t, AndoRows)
	settings := ando
	settings.Endpoint = endpoint
	proposals, err := New(settings, "MiniPortals/1 (test)").Proposals(context.Background())
	require.NoError(t, err)
	assert.Contains(t, *query, "?item wdt:P84 wd:Q208220")
	assert.Contains(t, *query, `IN ("en", "ja")`)

	require.Len(t, proposals, 3)
	church, akita, wind := proposals[0], proposals[1], proposals[2]

	assert.Equal(t, "Church of the Light", church.Title)
	assert.Equal(t, []string{"茨木春日丘教会", "光の教会"}, church.Aliases)
	assert.Equal(t, "church building", church.Type)
	assert.Equal(t, 1989, church.Year)
	assert.Equal(t, "Q1655766", church.Wikidata)
	assert.Equal(t, "https://www.wikidata.org/wiki/Q1655766", church.SourceURL)
	assert.Equal(t, "https://en.wikipedia.org/wiki/Church_of_the_Light", church.URL)
	assert.Equal(t, "Church of the Light – Wikipedia", church.LinkTitle)
	assert.Equal(t, "seed", church.MadeBy)
	assert.Equal(t, "https://commons.wikimedia.org/wiki/File:Church_of_Light.JPG", church.ImageURL,
		"of several pictures, the first by name")
	assert.Contains(t, *query, "wdt:P18 ?image")

	assert.Contains(t, *query, "wdt:P625 ?coordinates")
	assert.Equal(t, []store.Location{{Latitude: 34.8186, Longitude: 135.5372}}, church.Locations,
		"coordinates of one place become one location, and other globes are left out")
	assert.Equal(t, []store.Location{{Latitude: 34.7, Longitude: 135.1}, {Latitude: 39.7178, Longitude: 140.1233}}, akita.Locations)
	assert.Empty(t, wind.Locations)

	assert.Equal(t, "Akita Museum of Art", akita.Title)
	assert.Equal(t, 2013, akita.Year, "the opening is the building's date")
	assert.Empty(t, akita.URL)
	assert.Empty(t, akita.ImageURL)

	assert.Equal(t, "風の教会", wind.Title, "undated works come last")
	assert.Zero(t, wind.Year)
}

func TestWikidataErrorsAreReported(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "Query timeout", http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)
	settings := ando
	settings.Endpoint = server.URL
	_, err := New(settings, "MiniPortals/1 (test)").Proposals(context.Background())
	require.ErrorContains(t, err, "Query timeout")
}

func TestQueryOnlyTakesWikidataIDs(t *testing.T) {
	for _, settings := range []config.Wikidata{
		{Property: "P84 } DELETE", Item: "Q208220", Languages: []string{"en"}},
		{Property: "P84", Item: "wd:Q1", Languages: []string{"en"}},
		{Property: "P84", Item: "Q208220", Languages: []string{`en") }`}},
	} {
		_, err := Query(settings)
		assert.Error(t, err, settings)
	}
}
