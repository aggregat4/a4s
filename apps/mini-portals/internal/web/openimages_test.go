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
	"github.com/aggregat4/a4s/apps/mini-portals/internal/openverse"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/submit"
)

// openverseSite stands in for Openverse's API and for the sites with the
// pictures it finds. It keeps the searches it was asked for.
type openverseSite struct {
	*httptest.Server
	searches []string
	results  []map[string]any
	refuse   bool
	refused  int
}

func newOpenverseSite(t *testing.T) *openverseSite {
	t.Helper()
	site := &openverseSite{}
	site.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/auth_tokens/token/":
			assert.Equal(t, "id", r.PostFormValue("client_id"))
			assert.Equal(t, "secret", r.PostFormValue("client_secret"))
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "token", "expires_in": 3600})
		case "/v1/images/":
			assert.Equal(t, "Bearer token", r.Header.Get("Authorization"))
			assert.Equal(t, "by,by-sa,cc0,pdm", r.URL.Query().Get("license"))
			if site.refuse {
				site.refused++
				w.Header().Set("Retry-After", "60")
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"detail": "Request was throttled. Expected available in 60 seconds."}`))
				return
			}
			site.searches = append(site.searches, r.URL.Query().Get("q"))
			_ = json.NewEncoder(w).Encode(map[string]any{"results": site.results})
		case "/robots.txt":
			http.NotFound(w, r)
		default:
			_, _ = w.Write(photo(t, 900, 600, r.URL.Path[len(r.URL.Path)-1]))
		}
	}))
	t.Cleanup(site.Close)
	return site
}

// picture is a result as Openverse gives it: a picture on Flickr.
func (o *openverseSite) picture(id, title, creator string, tags ...string) map[string]any {
	named := make([]map[string]any, len(tags))
	for i, tag := range tags {
		named[i] = map[string]any{"name": tag}
	}
	return map[string]any{
		"title": title, "creator": creator, "source": "flickr", "license": "by-sa", "license_version": "2.0",
		"license_url":         "https://creativecommons.org/licenses/by-sa/2.0/",
		"foreign_landing_url": "https://www.flickr.com/photos/someone/" + id,
		"url":                 o.URL + "/photo/" + id, "width": 900, "height": 600, "tags": named,
	}
}

func openImaging(t *testing.T, site *openverseSite, commonsAPI string) (*testPortal, *submit.Worker) {
	t.Helper()
	db := openStore(t)
	portal, err := config.Parse([]byte(`{"title": "Tadao Ando", "images": {"commons_api": "` + commonsAPI + `",
		"openverse": {"subject": ["Tadao Ando"], "per_entry": 3, "endpoint": "` + site.URL + `/v1"}}}`))
	require.NoError(t, err)
	userAgent := config.DefaultUserAgent("https://ando.example.org")
	fetcher := fetch.New(fetch.Options{
		UserAgent: userAgent, MaxBytes: 1 << 20, Timeout: 5 * time.Second, AllowPrivate: true,
		Now: func() time.Time { return testNow },
	})
	pictures, err := openverse.New(openverse.Options{
		Endpoint: portal.Images.Openverse.Endpoint, ClientID: "id", ClientSecret: "secret", UserAgent: userAgent,
	})
	require.NoError(t, err)
	worker := &submit.Worker{Store: db, Fetcher: fetcher, Images: imageimport.New(db, fetcher, portal.Images, pictures)}
	return newPortal(t, db, Config{DevUser: "curator", ImageLimits: imageimport.Limits(portal.Images), OpenImages: true}), worker
}

func TestOpenlyLicensedPicturesAreFoundByAnEntrysNames(t *testing.T) {
	_, commonsAPI := imageSite(t)
	site := newOpenverseSite(t)
	p, worker := openImaging(t, site, commonsAPI)
	id, err := p.store.CreateEntry(context.Background(), store.EntryInput{
		Title: "Hyōgo Museum", Aliases: []string{"Art House", "兵庫県立美術館"},
	})
	require.NoError(t, err)
	commons := site.picture("9", "Hyogo Museum (104)", "Bujatt")
	commons["source"] = "wikimedia"
	commons["foreign_landing_url"] = "https://commons.wikimedia.org/w/index.php?curid=9"
	commons["url"] = "https://upload.wikimedia.org/wikipedia/commons/c/c6/Church_of_Light.JPG"
	site.results = []map[string]any{
		site.picture("101", "A bus in Kobe", "Ann"),
		site.picture("102", "Hyogo Museum, stairs", "Ann"),
		site.picture("103", "Stairs", "Ben", "tadaoando", "兵庫県立美術館"),
		site.picture("104", "Hyogo Museum", "Bujatt"), // the one on Commons
		commons,
		site.picture("105", "Hyogo Museum at night", "Cid"),
	}

	assert.Contains(t, p.get("/curate/entries/"+itoa(id)).body, "Search Openverse")
	path := "/curate/entries/" + itoa(id) + "/open-images"
	require.Equal(t, http.StatusSeeOther, p.post(path, nil).status)
	require.Equal(t, http.StatusSeeOther, p.post(path, nil).status, "asking twice searches once")
	importOnce(t, worker)
	worked, err := worker.ImportNext(context.Background())
	require.NoError(t, err)
	assert.False(t, worked)
	assert.Equal(t, []string{"Hyōgo Museum", "兵庫県立美術館", "Art House"}, site.searches)

	proposed, err := p.store.ProposedImages(context.Background())
	require.NoError(t, err)
	require.Len(t, proposed, 3)
	first := proposed[0]
	assert.Equal(t, "https://www.flickr.com/photos/someone/103", first.SourceURL, "the one that names the subject comes first")
	assert.Equal(t, "Ben, via Flickr", first.Credit)
	assert.Equal(t, store.LicenceOpen, first.Licence)
	assert.Equal(t, "CC BY-SA 2.0", first.LicenceName)
	assert.Equal(t, "https://creativecommons.org/licenses/by-sa/2.0/", first.LicenceURL)
	assert.Equal(t, "https://www.flickr.com/photos/someone/102", proposed[1].SourceURL)
	assert.Equal(t, "https://commons.wikimedia.org/wiki/File:Church_of_Light.JPG", proposed[2].SourceURL)
	assert.Contains(t, p.get("/curate/entries/"+itoa(id)).body, "proposed 3 images. Left out: 1 not named after the entry; "+
		"1 also on Wikimedia Commons; 1 beyond the number taken at a time.")

	// A rejected picture is not proposed again; the next one is.
	require.Equal(t, http.StatusSeeOther, p.post("/curate/images/"+itoa(first.ID)+"/reject", nil).status)
	require.Equal(t, http.StatusSeeOther, p.post(path, nil).status)
	importOnce(t, worker)
	proposed, err = p.store.ProposedImages(context.Background())
	require.NoError(t, err)
	require.Len(t, proposed, 3)
	assert.Equal(t, "https://www.flickr.com/photos/someone/105", proposed[2].SourceURL)
}

func TestAPhotographerGivesAnEntryAFewPictures(t *testing.T) {
	site := newOpenverseSite(t)
	p, worker := openImaging(t, site, site.URL)
	id := p.createEntry("Hill of the Buddha", 2015)
	for _, n := range []string{"201", "202", "203"} {
		site.results = append(site.results, site.picture(n, "Hill of the Buddha.", "Miki"))
	}
	require.Equal(t, http.StatusSeeOther, p.post("/curate/entries/"+itoa(id)+"/open-images", nil).status)
	importOnce(t, worker)
	assert.Contains(t, p.get("/curate/entries/"+itoa(id)).body,
		"proposed 2 images. Left out: 1 by a photographer with enough pictures here.")
}

func TestEveryEntryWithoutAnImageIsSearchedFor(t *testing.T) {
	site := newOpenverseSite(t)
	p, worker := openImaging(t, site, site.URL)
	with := p.createEntry("Church of the Light", 1989)
	p.createEntry("Koshino House", 1984)
	p.createEntry("Manabe House", 1977)
	discarded := p.createEntry("Some Other House", 1999)
	require.NoError(t, p.store.DiscardEntry(context.Background(), discarded, "By someone else"))
	require.Equal(t, http.StatusSeeOther, p.upload("/curate/entries/"+itoa(with)+"/images", photo(t, 800, 600, 9),
		url.Values{"licence": {"open"}}).status)

	require.Equal(t, http.StatusSeeOther, p.post("/curate/images/open", nil).status)
	assert.Contains(t, p.get("/curate/images").body, "2 entries are still to be searched for")
	importOnce(t, worker)
	importOnce(t, worker)
	assert.Equal(t, []string{"Koshino House", "Manabe House"}, site.searches)
	assert.NotContains(t, p.get("/curate/images").body, "still to be searched for")
}

func TestOpenversesRefusalIsShown(t *testing.T) {
	site := newOpenverseSite(t)
	site.refuse = true
	p, worker := openImaging(t, site, site.URL)
	ids := []int64{p.createEntry("Koshino House", 1984), p.createEntry("Manabe House", 1977)}
	require.Equal(t, http.StatusSeeOther, p.post("/curate/images/open", nil).status)
	for _, id := range ids {
		importOnce(t, worker)
		assert.Contains(t, p.get("/curate/entries/"+itoa(id)).body,
			"Openverse answered 429 Too Many Requests: Request was throttled. Expected available in 60 seconds. (it is not asked again before ")
	}
	assert.Equal(t, 1, site.refused, "Openverse is left alone for the other entries")
}

func TestOpenverseIsNamedOnlyWhereItIsUsed(t *testing.T) {
	site := newOpenverseSite(t)
	p, _ := openImaging(t, site, site.URL)
	assert.Contains(t, p.get("/").body, "This site is not endorsed or certified by Openverse.")
	assert.Equal(t, http.StatusForbidden, p.postFrom("/curate/images/open", nil, "cross-site").status)

	plain := newDevPortal(t)
	id := plain.createEntry("Koshino House", 1984)
	assert.NotContains(t, plain.get("/").body, "Openverse")
	assert.NotContains(t, plain.get("/curate/images").body, "Openverse")
	assert.NotContains(t, plain.get("/curate/entries/"+itoa(id)).body, "Openverse")
}
