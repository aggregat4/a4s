package web

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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
