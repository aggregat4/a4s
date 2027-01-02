package web

import (
	"context"
	"net/http"
	"net/url"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/config"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
)

func (p *testPortal) locations(id int64) []store.Location {
	p.t.Helper()
	entry, err := p.store.Entry(context.Background(), id)
	require.NoError(p.t, err)
	return entry.Locations
}

func TestCuratorEditsAnEntrysLocations(t *testing.T) {
	p := newDevPortal(t)
	id := p.createEntry("Benesse House", 1992)
	path := "/curate/entries/" + itoa(id)
	save := func(locations string) response {
		return p.post(path, url.Values{"title": {"Benesse House"}, "locations": {locations}})
	}

	require.Equal(t, http.StatusSeeOther, save("34.445, 133.9911 Museum\r\n\r\n34.44612345678,133.9899,  Oval\n34.445, 133.9911 Again").status)
	assert.Equal(t, []store.Location{
		{Latitude: 34.445, Longitude: 133.9911, Label: "Museum"},
		{Latitude: 34.446123, Longitude: 133.9899, Label: "Oval"},
	}, p.locations(id))
	page := p.get(path)
	assert.Contains(t, page.body, "34.445, 133.9911 Museum\n34.446123, 133.9899 Oval</textarea>")
	assert.Contains(t, page.body, `href="https://www.openstreetmap.org/?mlat=34.445&amp;mlon=133.9911#map=17/34.445/133.9911"`)

	// A mistake is shown with what was typed, and changes nothing.
	for typed, message := range map[string]string{
		"somewhere in Japan":  "is not a latitude and a longitude",
		"133.9911, 34.445":    "The latitude comes first.",
		"34.445, 133.9911abc": "is not a latitude and a longitude",
	} {
		res := save(typed)
		assert.Equal(t, http.StatusBadRequest, res.status, typed)
		assert.Contains(t, res.body, message)
		assert.Contains(t, res.body, typed+"</textarea>")
	}
	assert.Len(t, p.locations(id), 2)

	require.Equal(t, http.StatusSeeOther, save("").status)
	assert.Empty(t, p.locations(id))
}

// Merging gives an entry the other's locations only when it has none.
func TestMergingKeepsOneEntrysLocations(t *testing.T) {
	p := newDevPortal(t)
	ctx := context.Background()
	create := func(title string, locations ...store.Location) int64 {
		id, err := p.store.CreateEntry(ctx, store.EntryInput{Title: title, Slug: slugify(title), Locations: locations})
		require.NoError(t, err)
		return id
	}
	here, near := store.Location{Latitude: 34.8186, Longitude: 135.5372}, store.Location{Latitude: 34.8187, Longitude: 135.5373}
	a, b, c := create("A", here), create("B"), create("C", near)
	require.NoError(t, p.store.MergeEntry(ctx, a, b))
	assert.Equal(t, []store.Location{here}, p.locations(b))
	require.NoError(t, p.store.MergeEntry(ctx, c, b))
	assert.Equal(t, []store.Location{here}, p.locations(b))
}

// Entries from before locations were gathered get theirs from Wikidata,
// once a curator has checked them.
func TestMissingLocationsAreLookedUpAndReviewed(t *testing.T) {
	p, worker := seeding(t)
	ctx := context.Background()
	create := func(title, item string, locations ...store.Location) int64 {
		id, err := p.store.CreateEntry(ctx, store.EntryInput{Title: title, Slug: slugify(title), Wikidata: item, Locations: locations})
		require.NoError(t, err)
		return id
	}
	church := create("Church of the Light", "Q1655766")
	unbuilt := create("An unbuilt design", "")
	_, err := p.store.ProposeEntries(ctx, []store.EntryProposalInput{{Title: "Akita Museum of Art", Wikidata: "Q11483668", MadeBy: "seed"}})
	require.NoError(t, err)
	lookUp := func() string {
		require.Equal(t, http.StatusSeeOther, p.post("/curate/locations/find", nil).status)
		seedOnce(t, worker)
		return p.get("/curate/locations").body
	}

	page := p.get("/curate/locations").body
	assert.Contains(t, page, "Entries without a location (2)")
	page = lookUp()
	assert.Contains(t, page, "found locations for 2 works without one, 2 of them new.")
	assert.Contains(t, page, "Locations (1)")
	assert.Contains(t, page, `mlat=34.8186&amp;mlon=135.5372`)
	assert.Empty(t, p.locations(church), "nothing changes before the review")
	assert.Contains(t, p.get("/curate/new-entries").body, "39.7178, 140.1233</textarea>", "a proposed entry is reviewed with its location")

	pending, err := p.store.PendingLocationProposals(ctx)
	require.NoError(t, err)
	require.Len(t, pending, 1)
	id := itoa(pending[0].ID)
	assert.Equal(t, http.StatusBadRequest, p.post("/curate/location-proposals/approve", nil).status)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/location-proposals/"+id+"/reject", nil).status)
	assert.Empty(t, p.locations(church))
	again := p.post("/curate/location-proposals/approve", url.Values{"location": {id}})
	assert.Equal(t, http.StatusBadRequest, again.status)
	assert.Contains(t, again.body, "no longer wait for review")

	// A rejected location is not suggested again.
	page = lookUp()
	assert.Contains(t, page, "found locations for 1 work without one, none of them new.")
	assert.Contains(t, page, "No locations wait for review.")

	// Another suggestion, approved.
	n, err := p.store.ProposeLocations(ctx, map[string][]store.Location{"Q1655766": {{Latitude: 34.8187, Longitude: 135.5373}}})
	require.NoError(t, err)
	require.Equal(t, 1, n)
	pending, err = p.store.PendingLocationProposals(ctx)
	require.NoError(t, err)
	require.Len(t, pending, 1)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/location-proposals/approve", url.Values{"location": {itoa(pending[0].ID)}}).status)
	assert.Equal(t, []store.Location{{Latitude: 34.8187, Longitude: 135.5373}}, p.locations(church))
	assert.Empty(t, p.locations(unbuilt))
	assert.Contains(t, lookUp(), "found locations for 0 works without one")
}

func TestPortalsWithoutSeedSettingsDoNotLookUpLocations(t *testing.T) {
	p := newDevPortal(t)
	assert.NotContains(t, p.get("/curate/locations").body, "Look up locations in Wikidata")
	assert.Equal(t, http.StatusNotFound, p.post("/curate/locations/find", nil).status)
}

func newMapPortal(t *testing.T) *testPortal {
	return newPortal(t, openStore(t), Config{
		DevUser: "curator",
		Map:     &config.Map{Tiles: "https://tiles.example/{z}/{x}/{y}.mvt", MaxZoom: 14, CuratorTiles: "https://images.example/{z}/{x}/{y}.png"},
		Client:  fstest.MapFS{"map.js": {Data: []byte("export {}")}, "map-base.css": {Data: []byte("")}},
	})
}

// Only pages with a map run a script, and only the portal's own; they may
// read from the tile server and from no other site.
func TestOnlyPagesWithAMapRunScripts(t *testing.T) {
	p := newMapPortal(t)
	ctx := context.Background()
	_, err := p.store.CreateEntry(ctx, store.EntryInput{Title: "Church", Slug: "church",
		Locations: []store.Location{{Latitude: 34.8186, Longitude: 135.5372, Label: "Chapel"}}})
	require.NoError(t, err)
	p.createEntry("An unbuilt design", 1990)

	located := p.get("/works/1/church")
	policy := located.header.Get("Content-Security-Policy")
	assert.Contains(t, policy, "default-src 'self'; connect-src 'self' https://tiles.example;")
	assert.NotContains(t, policy, "script-src 'none'")
	assert.Contains(t, policy, "require-trusted-types-for 'script'; trusted-types 'none'")
	assert.Contains(t, located.body, `data-tiles="https://tiles.example/{z}/{x}/{y}.mvt"`)
	assert.Contains(t, located.body, `data-latitude="34.8186" data-longitude="135.5372"><span class="location-label">Chapel</span>`)
	assert.Contains(t, located.body, "© OpenStreetMap")
	assert.Equal(t, http.StatusOK, p.get("/client/map.js").status)

	overview := p.get("/map")
	assert.Equal(t, policy, overview.header.Get("Content-Security-Policy"))
	assert.Contains(t, overview.body, `<a class="entry-link" href="/works/1/church">Church (Chapel)</a>`)
	assert.NotContains(t, overview.body, "An unbuilt design")
	assert.Contains(t, p.get("/").body, `<a href="/map">Map</a>`)

	for _, path := range []string{"/works/2/an-unbuilt-design", "/", "/curate", "/recent"} {
		page := p.get(path)
		assert.Contains(t, page.header.Get("Content-Security-Policy"), "script-src 'none'", path)
		assert.NotContains(t, page.body, "<script", path)
	}
}

// A portal without map settings lists the locations, with links to
// OpenStreetMap.
func TestPortalsWithoutAMapListLocations(t *testing.T) {
	p := newDevPortal(t)
	_, err := p.store.CreateEntry(context.Background(), store.EntryInput{Title: "Church", Slug: "church",
		Locations: []store.Location{{Latitude: 34.8186, Longitude: 135.5372}}})
	require.NoError(t, err)
	page := p.get("/works/1/church")
	assert.Contains(t, page.body, "mlat=34.8186&amp;mlon=135.5372")
	assert.NotContains(t, page.body, `class="map"`)
	assert.Contains(t, page.header.Get("Content-Security-Policy"), "script-src 'none'")
	assert.NotContains(t, page.body, `href="/map"`)
	assert.Equal(t, http.StatusNotFound, p.get("/client/map.js").status)
	assert.Equal(t, http.StatusNotFound, p.get("/map").status)
}

func TestAPortalWithAMapNeedsItsClient(t *testing.T) {
	_, err := NewHandler(Config{Store: openStore(t), Client: EmbeddedClient(),
		Map: &config.Map{Tiles: "https://tiles.example/{z}/{x}/{y}.mvt", MaxZoom: 14, CuratorTiles: "https://images.example/{z}/{x}/{y}.png"}})
	require.ErrorContains(t, err, "MINIPORTALS_CLIENT_DIR")
}

// Curators see the suggested locations on a map too, when there are any.
func TestSuggestedLocationsAreOnAMap(t *testing.T) {
	p := newMapPortal(t)
	ctx := context.Background()
	assert.Contains(t, p.get("/curate/locations").header.Get("Content-Security-Policy"), "script-src 'none'")
	_, err := p.store.CreateEntry(ctx, store.EntryInput{Title: "Church", Slug: "church", Wikidata: "Q1"})
	require.NoError(t, err)
	_, err = p.store.ProposeLocations(ctx, map[string][]store.Location{"Q1": {{Latitude: 34.8186, Longitude: 135.5372}}})
	require.NoError(t, err)

	page := p.get("/curate/locations")
	assert.Contains(t, page.header.Get("Content-Security-Policy"), "connect-src 'self' https://images.example;")
	assert.Contains(t, page.body, `data-latitude="34.8186" data-longitude="135.5372"`)
	assert.Contains(t, page.body, `data-tiles="https://images.example/{z}/{x}/{y}.png" data-images`)
	// A refused form is shown with its map.
	refused := p.post("/curate/location-proposals/approve", nil)
	assert.Equal(t, http.StatusBadRequest, refused.status)
	assert.Contains(t, refused.header.Get("Content-Security-Policy"), "connect-src 'self' https://images.example;")
}

// The entry's form has the same map, for an entry without a location too.
func TestAnEntrysFormHasAMap(t *testing.T) {
	p := newMapPortal(t)
	path := "/curate/entries/" + itoa(p.createEntry("Benesse House", 1992))
	for _, page := range []response{p.get(path), p.post(path, url.Values{"title": {"Benesse House"}, "locations": {"nowhere"}})} {
		assert.Contains(t, page.header.Get("Content-Security-Policy"), "connect-src 'self' https://images.example;")
		assert.Contains(t, page.body, `data-tiles="https://images.example/{z}/{x}/{y}.png" data-images`)
		assert.Contains(t, page.body, "Add a point")
	}

	p = newDevPortal(t)
	page := p.get("/curate/entries/" + itoa(p.createEntry("Benesse House", 1992)))
	assert.Contains(t, page.header.Get("Content-Security-Policy"), "script-src 'none'")
	assert.NotContains(t, page.body, "Add a point")
}

// A curator can move a suggested location before adding it.
func TestSuggestedLocationsAreCorrected(t *testing.T) {
	p := newMapPortal(t)
	ctx := context.Background()
	here := store.Location{Latitude: 43.064992, Longitude: 142.623361}
	suggested := map[string][]store.Location{}
	for _, item := range []string{"Q1", "Q2", "Q3"} {
		_, err := p.store.CreateEntry(ctx, store.EntryInput{Title: item, Slug: slugify(item), Wikidata: item})
		require.NoError(t, err)
		suggested[item] = []store.Location{here}
	}
	_, err := p.store.ProposeLocations(ctx, suggested)
	require.NoError(t, err)
	pending, err := p.store.PendingLocationProposals(ctx)
	require.NoError(t, err)
	require.Len(t, pending, 3)
	id := func(i int) string { return itoa(pending[i].ID) }

	// A mistake changes nothing.
	wrong := p.post("/curate/location-proposals/approve", url.Values{"location": {id(0)}, "corrected-" + id(0): {"143, 42"}})
	assert.Equal(t, http.StatusBadRequest, wrong.status)
	assert.Empty(t, p.locations(pending[0].EntryID))

	// Only the checked are added, and the others stay moved.
	added := p.post("/curate/location-proposals/approve", url.Values{"location": {id(0)},
		"corrected-" + id(0): {"43.063757, 142.626239"}, "corrected-" + id(1): {"43.1, 142.1"}, "corrected-" + id(2): {""}})
	require.Equal(t, http.StatusSeeOther, added.status)
	assert.Equal(t, []store.Location{{Latitude: 43.063757, Longitude: 142.626239}}, p.locations(pending[0].EntryID))
	list := added.header.Get("Location")
	assert.Equal(t, "/curate/locations?corrected-"+id(1)+"=43.1%2C+142.1", list)
	page := p.get(list).body
	assert.Contains(t, page, `name="corrected-`+id(1)+`" value="43.1, 142.1"`)
	assert.Contains(t, page, `name="corrected-`+id(2)+`" value=""`)

	// One that was not moved is added where it was suggested.
	require.Equal(t, http.StatusSeeOther, p.post("/curate/location-proposals/approve", url.Values{"location": {id(2)}}).status)
	assert.Equal(t, []store.Location{here}, p.locations(pending[2].EntryID))

	// The wrong point is not suggested again, even once the entry has none.
	require.Equal(t, http.StatusSeeOther, p.post("/curate/entries/"+itoa(pending[0].EntryID), url.Values{"title": {"Q1"}}).status)
	n, err := p.store.ProposeLocations(ctx, suggested)
	require.NoError(t, err)
	assert.Zero(t, n)
}
