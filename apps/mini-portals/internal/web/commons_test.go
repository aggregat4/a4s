package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/config"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/fetch"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/imageimport"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/seed"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/submit"
)

// commonsSite stands in for Wikimedia Commons: a category of four works,
// given in two rounds, and the pictures in the one of the Church of the
// Light.
func commonsSite(t *testing.T) string {
	t.Helper()
	work := func(name, item string, files int) map[string]any {
		page := map[string]any{"title": "Category:" + name, "categoryinfo": map[string]any{"files": files}}
		if item != "" {
			page["pageprops"] = map[string]any{"wikibase_item": item}
		}
		return page
	}
	var server *httptest.Server
	file := func(name, artist, mime string) map[string]any {
		return map[string]any{"title": "File:" + name, "imageinfo": []any{map[string]any{
			"thumburl": server.URL + "/file/" + name, "descriptionurl": "https://commons.wikimedia.org/wiki/File:" + name, "mime": mime,
			"extmetadata": map[string]any{"Artist": map[string]any{"value": artist}, "LicenseShortName": map[string]any{"value": "CC BY 4.0"}},
		}}}
	}
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		answer := map[string]any{}
		switch {
		case r.URL.Path == "/robots.txt":
			http.NotFound(w, r)
			return
		case r.URL.Path != "/w/api.php":
			_, _ = w.Write(photo(t, 900, 600, r.URL.Path[len("/file/")]))
			return
		case q.Get("gcmtype") == "file":
			assert.Equal(t, "Category:Church of the Light (Ibaraki)", q.Get("gcmtitle"))
			answer["query"] = map[string]any{"pages": []any{
				file("C.jpg", "Ben", "image/jpeg"), file("B.jpg", "Ann", "image/jpeg"), file("A.jpg", "Ann", "image/jpeg"),
				file("Plan.svg", "Cas", "image/svg+xml"), file("Tour.webm", "Cas", "video/webm"),
			}}
		case q.Get("gcmcontinue") == "":
			assert.Equal(t, "Category:Buildings by Andō Tadao", q.Get("gcmtitle"))
			answer["continue"] = map[string]any{"gcmcontinue": "more", "continue": "gcmcontinue||"}
			answer["query"] = map[string]any{"pages": []any{
				work("Church of the Light (Ibaraki)", "Q1655766", 5), work("Row House", "", 1),
			}}
		default:
			clark := work("Clark Center (museum)", "", 3)
			clark["coordinates"] = []any{map[string]any{"lat": 36.5, "lon": -119.5}}
			// Linked to Wikidata's item for the category, not the museum's.
			answer["query"] = map[string]any{"pages": []any{clark, work("Akita art museum", "Q999", 0)}}
		}
		_ = json.NewEncoder(w).Encode(answer)
	}))
	t.Cleanup(server.Close)
	return server.URL + "/w/api.php"
}

func TestWorksAndPicturesComeFromACommonsCategory(t *testing.T) {
	ctx := context.Background()
	api := commonsSite(t)
	db := openStore(t)
	portal, err := config.Parse([]byte(`{"title": "Tadao Ando", "images": {"commons_api": "` + api + `"}, "seed": {
		"wikidata": {"property": "P84", "item": "Q208220", "languages": ["en", "ja"], "endpoint": "` + wikidata(t) + `"},
		"commons": {"category": "Category:Buildings by Andō Tadao"}}}`))
	require.NoError(t, err)
	fetcher := fetch.New(fetch.Options{UserAgent: "MiniPortals/1 (test)", MaxBytes: 1 << 20, Timeout: 5 * time.Second,
		AllowPrivate: true, Now: func() time.Time { return testNow }})
	seeder := seed.New(portal.Seed.Wikidata, "MiniPortals/1 (test)")
	category := portal.Seed.Commons.Category
	worker := &submit.Worker{Store: db, Fetcher: fetcher, Seeder: seeder,
		Commons: seed.NewCommons(seeder, fetcher, portal.Images.CommonsAPI, category),
		Images:  imageimport.New(db, fetcher, portal.Images, nil)}
	p := newPortal(t, db, Config{DevUser: "curator", Seeding: true, CommonsCategory: category})

	// The church is an entry without pictures; the row house was discarded.
	church := p.createEntry("Church of the Light", 1989)
	// It was added by hand, and Wikidata's proposal for it rejected.
	_, err = db.ProposeEntries(ctx, []store.EntryProposalInput{{Title: "Church of the Light", Wikidata: "Q1655766", MadeBy: "seed"}})
	require.NoError(t, err)
	require.Equal(t, http.StatusSeeOther,
		p.post("/curate/entry-proposals/"+entryProposalID(t, db, "Church of the Light")+"/reject", nil).status)
	rowHouse := p.createEntry("Row House", 1976)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/entries/"+itoa(rowHouse)+"/discard", url.Values{"reason": {"Not his"}}).status)

	require.Equal(t, http.StatusSeeOther, p.post("/curate/seed/commons", nil).status)
	assert.Equal(t, http.StatusBadRequest, p.post("/curate/seed/commons", nil).status, "a second request waits for the first")
	seedOnce(t, worker)
	page := p.get("/curate/new-entries").body
	assert.Contains(t, page, "found 4 works, 2 of them new, and looks for pictures of 1 entry.")
	proposals, err := db.PendingEntryProposals(ctx)
	require.NoError(t, err)
	require.Len(t, proposals, 2)
	akita, clark := proposals[0], proposals[1]
	assert.Equal(t, "Akita Museum of Art", akita.Title)
	assert.Equal(t, []string{"Akita art museum"}, akita.Aliases)
	assert.Equal(t, 2013, akita.Year, "Wikidata knows more")
	assert.Equal(t, "Q11483668", akita.Wikidata, "the museum's item, not its category's")
	assert.Equal(t, "https://commons.wikimedia.org/wiki/Category:Akita_art_museum", akita.SourceURL)
	assert.Empty(t, akita.ImageURL, "its category has no pictures")
	assert.Equal(t, "Clark Center", clark.Title)
	assert.Empty(t, clark.Wikidata)
	assert.Equal(t, []store.Location{{Latitude: 36.5, Longitude: -119.5}}, clark.Locations)

	// The church's pictures wait for review, one of each photographer first.
	importOnce(t, worker)
	images, err := db.ProposedImages(ctx)
	require.NoError(t, err)
	require.Len(t, images, 3)
	for i, want := range []string{"A.jpg", "C.jpg", "B.jpg"} {
		assert.Equal(t, church, images[i].EntryID)
		assert.Equal(t, "https://commons.wikimedia.org/wiki/File:"+want, images[i].SourceURL)
		assert.Equal(t, store.LicenceOpen, images[i].Licence)
	}

	// An approved work's category is searched for pictures when asked for.
	require.Equal(t, http.StatusSeeOther, p.post("/curate/entry-proposals/"+itoa(clark.ID)+"/approve",
		url.Values{"title": {"Clark Center"}, "commons_image": {"on"}}).status)
	imp, ok, err := db.ClaimImageImport(ctx)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, store.ImportCommons, imp.Source)
	assert.Equal(t, "https://commons.wikimedia.org/wiki/Category:Clark_Center_%28museum%29", imp.URL)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/entry-proposals/"+itoa(akita.ID)+"/reject", nil).status)

	// Nothing reviewed or looked at comes back.
	require.Equal(t, http.StatusSeeOther, p.post("/curate/seed/commons", nil).status)
	seedOnce(t, worker)
	assert.Contains(t, p.get("/curate/new-entries").body, "found 4 works, 0 of them new.")

	text := p.sourcesText()
	assert.Contains(t, text, "New entries 1 approved, 1 rejected.")
	assert.Contains(t, text, "Images 0 approved, 0 rejected, 3 waiting.")
}

func TestPortalsWithoutACommonsCategoryDoNotOfferIt(t *testing.T) {
	p, _ := seeding(t)
	assert.NotContains(t, p.get("/curate/new-entries").body, "/curate/seed/commons")
	assert.Equal(t, http.StatusNotFound, p.post("/curate/seed/commons", nil).status)
}
