package web

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/config"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/fetch"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/imageimport"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/submit"
)

// photo is a w × h PNG; shade tells pictures apart.
func photo(t *testing.T, w, h int, shade uint8) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{R: shade, G: uint8(x), B: uint8(y), A: 255})
		}
	}
	var b bytes.Buffer
	require.NoError(t, png.Encode(&b, img))
	return b.Bytes()
}

// upload posts an image file with its fields, as the entry page's form does.
func (p *testPortal) upload(path string, file []byte, fields url.Values) response {
	p.t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for key, values := range fields {
		for _, v := range values {
			require.NoError(p.t, form.WriteField(key, v))
		}
	}
	part, err := form.CreateFormFile("file", "photo.png")
	require.NoError(p.t, err)
	_, err = part.Write(file)
	require.NoError(p.t, err)
	require.NoError(p.t, form.Close())
	req, err := http.NewRequest(http.MethodPost, p.url+path, &body)
	require.NoError(p.t, err)
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	return p.do(req)
}

func TestCuratorUploadsAnImageAndPublishesIt(t *testing.T) {
	p := newDevPortal(t)
	id := p.createEntry("Church of the Light", 1989)
	entryPage := "/curate/entries/" + itoa(id)
	picture := photo(t, 900, 600, 10)

	// An image whose licence is not known stays private.
	res := p.upload(entryPage+"/images", picture, url.Values{
		"alt": {"The cross of light in the concrete wall"}, "credit": {"Boris"}, "licence": {"unknown"},
	})
	require.Equal(t, http.StatusSeeOther, res.status, res.body)
	images, err := p.store.EntryImages(context.Background(), id, false)
	require.NoError(t, err)
	require.Len(t, images, 1)
	img := images[0]
	assert.Equal(t, 900, img.Width)
	assert.Equal(t, 640, img.SmallWidth)
	media := "/media/" + itoa(img.ID)

	assert.Contains(t, p.get(entryPage).body, "Private · Licence unknown · Boris")
	assert.NotContains(t, p.follow("/works/"+itoa(id)).body, media)
	assert.Equal(t, http.StatusNotFound, p.get(media).status)
	assert.Equal(t, http.StatusNotFound, p.get(media+"/small").status)
	private := p.get("/curate" + media + "/small")
	assert.Equal(t, http.StatusOK, private.status)
	assert.Equal(t, "image/jpeg", private.header.Get("Content-Type"))
	assert.Equal(t, "private, no-cache", private.header.Get("Cache-Control"))

	// The curator publishes it explicitly; its credit is shown with it.
	res = p.post("/curate/images/"+itoa(img.ID), url.Values{
		"alt": {"The cross of light in the concrete wall"}, "credit": {"Boris"}, "licence": {"permission"},
		"source_url": {"https://example.org/photos/church"}, "published": {"on"},
	})
	require.Equal(t, http.StatusSeeOther, res.status, res.body)
	public := p.follow("/works/" + itoa(id))
	assert.Contains(t, public.body, `<img src="`+media+`/small" width="640" height="427" alt="The cross of light in the concrete wall" loading="lazy">`)
	assert.Contains(t, public.body, `<span class="image-author">Boris</span>`)
	assert.Contains(t, public.body, `<a class="image-source" href="https://example.org/photos/church">Source</a>`)
	full := p.get(media)
	assert.Equal(t, http.StatusOK, full.status)
	assert.Equal(t, "public, max-age=31536000, immutable", full.header.Get("Cache-Control"))
	req, err := http.NewRequest(http.MethodGet, p.url+media, nil)
	require.NoError(t, err)
	req.Header.Set("If-None-Match", full.header.Get("ETag"))
	assert.Equal(t, http.StatusNotModified, p.do(req).status)
	assert.Contains(t, p.get("/recent").body, "New image of")
	assert.Contains(t, p.get("/feed.xml").body, "New image of Church of the Light")

	// Unpublished, it is gone from the public site and its news.
	res = p.post("/curate/images/"+itoa(img.ID), url.Values{
		"alt": {"The cross of light in the concrete wall"}, "licence": {"permission"},
	})
	require.Equal(t, http.StatusSeeOther, res.status)
	assert.Equal(t, http.StatusNotFound, p.get(media).status)
	assert.NotContains(t, p.get("/recent").body, "New image of")

	// The same picture is not added twice, and only images are taken.
	res = p.upload(entryPage+"/images", picture, url.Values{"alt": {"Again"}, "licence": {"open"}})
	assert.Equal(t, http.StatusBadRequest, res.status)
	assert.Contains(t, res.body, "The entry has this image already.")
	res = p.upload(entryPage+"/images", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`),
		url.Values{"alt": {"A drawing"}, "licence": {"open"}})
	assert.Equal(t, http.StatusBadRequest, res.status)
	assert.Contains(t, res.body, "not a JPEG, PNG, GIF or WebP image")
	res = p.upload(entryPage+"/images", photo(t, 900, 600, 20), url.Values{"licence": {"open"}})
	assert.Equal(t, http.StatusSeeOther, res.status, "a description is optional")
}

func TestAnEntrysImagesComeAfterItsPost(t *testing.T) {
	p := newDevPortal(t)
	id := p.createEntry("Church of the Light", 1989)
	entryPage := "/curate/entries/" + itoa(id)
	require.Equal(t, http.StatusSeeOther, p.post(entryPage, url.Values{
		"title": {"Church of the Light"}, "year": {"1989"}, "post": {"A chapel."}, "locations": {"34.8186, 135.5372"},
	}).status)
	require.Equal(t, http.StatusSeeOther, p.post(entryPage+"/links",
		url.Values{"url": {"https://example.org/church"}, "title": {"Chapel"}}).status)
	require.Equal(t, http.StatusSeeOther, p.upload(entryPage+"/images", photo(t, 900, 600, 10),
		url.Values{"alt": {"The cross of light"}, "licence": {"permission"}, "published": {"on"}}).status)

	page := p.follow("/works/" + itoa(id)).body
	last := -1
	for _, part := range []string{`class="entry-post"`, `id="images-heading"`, `id="location-heading"`, `id="resources-heading"`} {
		at := strings.Index(page, part)
		require.NotEqual(t, -1, at, part)
		assert.Greater(t, at, last, part)
		last = at
	}
}

func TestTheIndexShowsEachEntrysFirstPublishedImage(t *testing.T) {
	p := newDevPortal(t)
	church := p.createEntry("Church of the Light", 1989)
	p.createEntry("Row House in Sumiyoshi", 1976)
	published := url.Values{"alt": {"The cross of light"}, "licence": {"permission"}, "published": {"on"}}
	require.Equal(t, http.StatusSeeOther, p.upload("/curate/entries/"+itoa(church)+"/images", photo(t, 900, 600, 10), published).status)
	require.Equal(t, http.StatusSeeOther, p.upload("/curate/entries/"+itoa(church)+"/images", photo(t, 600, 900, 20), published).status)
	images, err := p.store.EntryImages(context.Background(), church, false)
	require.NoError(t, err)
	require.Len(t, images, 2)
	first := "/media/" + itoa(images[0].ID)

	// The thumbnail's shorter side is 160 pixels; it adds nothing to the
	// link's name, which is the entry's title.
	index := p.get("/").body
	assert.Contains(t, index, `<img class="entry-thumb" src="`+first+`/thumb" width="240" height="160" alt="" loading="lazy">`)
	assert.NotContains(t, index, "/media/"+itoa(images[1].ID))
	assert.Equal(t, 1, strings.Count(index, `class="entry-thumb"`), "the row house has no image")
	thumb := p.get(first + "/thumb")
	assert.Equal(t, http.StatusOK, thumb.status)
	assert.Equal(t, "image/jpeg", thumb.header.Get("Content-Type"))
	assert.NotEqual(t, p.get(first+"/small").header.Get("ETag"), thumb.header.Get("ETag"))
	assert.Equal(t, http.StatusNotFound, p.get(first+"/large").status)

	// Unpublished, the first image leaves the index to the next one.
	require.Equal(t, http.StatusSeeOther, p.post("/curate/images/"+itoa(images[0].ID),
		url.Values{"alt": {"The cross of light"}, "licence": {"permission"}}).status)
	index = p.get("/").body
	assert.NotContains(t, index, first)
	assert.Contains(t, index, `src="/media/`+itoa(images[1].ID)+`/thumb" width="160" height="240"`)
	assert.Equal(t, http.StatusNotFound, p.get(first+"/thumb").status)
}

func TestImagesAreMovedAndRemoved(t *testing.T) {
	p := newDevPortal(t)
	id := p.createEntry("Church of the Light", 1989)
	for i, alt := range []string{"Outside", "Inside"} {
		res := p.upload("/curate/entries/"+itoa(id)+"/images", photo(t, 400, 300, uint8(i)),
			url.Values{"alt": {alt}, "licence": {"open"}, "published": {"on"}})
		require.Equal(t, http.StatusSeeOther, res.status, res.body)
	}
	alts := func() []string {
		images, err := p.store.EntryImages(context.Background(), id, true)
		require.NoError(t, err)
		var alts []string
		for _, img := range images {
			alts = append(alts, img.Alt)
		}
		return alts
	}
	images, err := p.store.EntryImages(context.Background(), id, true)
	require.NoError(t, err)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/images/"+itoa(images[1].ID)+"/move", url.Values{"direction": {"up"}}).status)
	assert.Equal(t, []string{"Inside", "Outside"}, alts())
	require.Equal(t, http.StatusSeeOther, p.post("/curate/images/"+itoa(images[1].ID)+"/delete", nil).status)
	assert.Equal(t, []string{"Outside"}, alts())
}

// imageSite serves a page with pictures, the pictures, and a stand-in for
// Wikimedia Commons' API, which points at a file on the same site.
func imageSite(t *testing.T) (site, commonsAPI string) {
	t.Helper()
	hero, inside, tiny := photo(t, 1200, 800, 1), photo(t, 800, 600, 2), photo(t, 120, 80, 3)
	commons := photo(t, 1000, 1300, 4)
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			_, _ = w.Write([]byte("User-agent: *\nDisallow: /private/\n"))
		case "/church":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<!doctype html><html><head><title>Church of the Light</title>
<meta property="og:image" content="/img/hero.png"></head><body><article>
<p>The chapel in Ibaraki, Osaka, was completed in 1989. A cross is cut into the concrete wall behind the altar.</p>
<img src="/img/inside.png" alt="">
<img src="/img/icon.png" width="16" height="16" alt="">
<img src="/img/tiny.png" alt="">
<img src="/private/plan.png" alt="">
<p>The building is a simple concrete box, crossed by a freestanding wall at fifteen degrees.</p>
</article></body></html>`))
		case "/img/hero.png":
			_, _ = w.Write(hero)
		case "/img/inside.png":
			_, _ = w.Write(inside)
		case "/img/tiny.png":
			_, _ = w.Write(tiny)
		case "/commons/Church_of_Light.jpg":
			_, _ = w.Write(commons)
		case "/w/api.php":
			assert.Equal(t, "File:Church_of_Light.JPG", r.URL.Query().Get("titles"))
			assert.Contains(t, r.UserAgent(), "MiniPortals")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"query": map[string]any{"pages": []any{map[string]any{
				"imageinfo": []any{map[string]any{
					"thumburl":       server.URL + "/commons/Church_of_Light.jpg",
					"descriptionurl": "https://commons.wikimedia.org/wiki/File:Church_of_Light.JPG",
					"extmetadata": map[string]any{
						"ObjectName":       map[string]any{"value": "Church of Light"},
						"Artist":           map[string]any{"value": `The original uploader was <a href="https://en.wikipedia.org/wiki/User:Bujatt">Bujatt</a> at English Wikipedia.`},
						"LicenseShortName": map[string]any{"value": "CC BY-SA 2.5"},
						"LicenseUrl":       map[string]any{"value": "https://creativecommons.org/licenses/by-sa/2.5"},
					},
				}},
			}}}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server.URL, server.URL + "/w/api.php"
}

func importing(t *testing.T, commonsAPI string) (*testPortal, *submit.Worker) {
	t.Helper()
	db := openStore(t)
	portal, err := config.Parse([]byte(`{"title": "Tadao Ando", "images": {"commons_api": "` + commonsAPI + `"}}`))
	require.NoError(t, err)
	portal.Fetch.UserAgent = config.DefaultUserAgent("https://ando.example.org")
	fetcher := fetch.New(fetch.Options{
		UserAgent: portal.Fetch.UserAgent, MaxBytes: 1 << 20, Timeout: 5 * time.Second, AllowPrivate: true,
		Now: func() time.Time { return testNow },
	})
	worker := &submit.Worker{Store: db, Fetcher: fetcher,
		Images: imageimport.New(db, fetcher, portal.Images, nil)}
	return newPortal(t, db, Config{DevUser: "curator", ImageLimits: imageimport.Limits(portal.Images)}), worker
}

func importOnce(t *testing.T, worker *submit.Worker) {
	t.Helper()
	worked, err := worker.ImportNext(context.Background())
	require.NoError(t, err)
	require.True(t, worked)
}

func TestApprovedLinksProposeTheirPagesImages(t *testing.T) {
	site, commonsAPI := imageSite(t)
	p, worker := importing(t, commonsAPI)
	id := p.createEntry("Church of the Light", 1989)
	proposal, err := p.store.CreateProposal(context.Background(), store.ProposalInput{
		URL: site + "/church", Title: "Church of the Light", SourceURL: site + "/church", MadeBy: "curator",
	})
	require.NoError(t, err)
	assert.Contains(t, p.get("/curate").body, `name="page_images" checked`)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/proposals/"+itoa(proposal)+"/approve", url.Values{
		"entry": {itoa(id)}, "url": {site + "/church"}, "title": {"Church of the Light"}, "page_images": {"on"},
	}).status)
	importOnce(t, worker)

	// The og:image and the article's picture are proposed; the icon, the
	// thumbnail and the page robots may not read are not.
	page := p.get("/curate/images")
	assert.Contains(t, page.body, "Images (2)")
	proposed, err := p.store.ProposedImages(context.Background())
	require.NoError(t, err)
	require.Len(t, proposed, 2)
	hero, inside := proposed[0], proposed[1]
	assert.Equal(t, site+"/img/hero.png", hero.FileURL)
	assert.Equal(t, store.LicenceUnknown, hero.Licence)
	assert.Equal(t, "Church of the Light (127.0.0.1)", hero.Credit)
	assert.Equal(t, site+"/church", hero.SourceURL)
	assert.Contains(t, page.body, `<img src="/curate/media/`+itoa(hero.ID)+`/small" width="640" height="427"`)
	assert.NotContains(t, page.body, `name="published" checked`, "an unknown licence is not published by default")
	imports, err := p.store.ImageImports(context.Background(), id, 5)
	require.NoError(t, err)
	assert.Equal(t, "done", imports[0].State)
	assert.Equal(t, "Left out: 1 too small; 1 could not be read. "+
		"The first that could not be read: the site's robots.txt asks robots not to read this page.", imports[0].Error)

	require.Equal(t, http.StatusSeeOther, p.post("/curate/images/"+itoa(hero.ID)+"/approve", url.Values{
		"entry": {itoa(id)}, "alt": {"The chapel from the street"}, "credit": {hero.Credit}, "licence": {"unknown"},
		"source_url": {hero.SourceURL},
	}).status)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/images/"+itoa(inside.ID)+"/reject", nil).status)
	assert.Contains(t, p.get("/curate/images").body, "No images wait for review.")
	assert.Contains(t, p.get("/curate/entries/"+itoa(id)).body, "Private · Licence unknown")

	// Looking again proposes neither the approved nor the rejected picture.
	require.Equal(t, http.StatusSeeOther, p.post("/curate/entries/"+itoa(id)+"/image-imports",
		url.Values{"url": {site + "/church"}}).status)
	importOnce(t, worker)
	assert.Contains(t, p.get("/curate/entries/"+itoa(id)).body, "proposed 0 images. Left out: 2 rejected or already there; 1 too small; 1 could not be read.")
}

func TestPicturesFromWikimediaCommonsBringTheirLicence(t *testing.T) {
	_, commonsAPI := imageSite(t)
	p, worker := importing(t, commonsAPI)
	id := p.createEntry("Church of the Light", 1989)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/entries/"+itoa(id)+"/image-imports",
		url.Values{"url": {"https://commons.wikimedia.org/wiki/File:Church_of_Light.JPG"}}).status)
	assert.Contains(t, p.get("/curate/entries/"+itoa(id)).body, "waiting.")
	importOnce(t, worker)

	proposed, err := p.store.ProposedImages(context.Background())
	require.NoError(t, err)
	require.Len(t, proposed, 1)
	img := proposed[0]
	assert.Equal(t, "Church of Light", img.Alt)
	assert.Equal(t, "The original uploader was Bujatt at English Wikipedia., via Wikimedia Commons", img.Credit)
	assert.Equal(t, store.LicenceOpen, img.Licence)
	assert.Equal(t, "CC BY-SA 2.5", img.LicenceName)
	assert.Equal(t, 1000, img.Width)
	assert.Contains(t, p.get("/curate/images").body, `name="published" checked`, "an open licence is published by default")

	in := img.ReviewInput()
	require.Equal(t, http.StatusSeeOther, p.post("/curate/images/"+itoa(img.ID)+"/approve", url.Values{
		"entry": {itoa(id)}, "alt": {"The cross of light"}, "credit": {"Bujatt, via Wikimedia Commons"},
		"licence": {in.Licence}, "licence_name": {in.LicenceName}, "licence_url": {in.LicenceURL},
		"source_url": {in.SourceURL}, "published": {"on"},
	}).status)
	public := p.follow("/works/" + itoa(id))
	assert.Contains(t, public.body, `alt="The cross of light"`)
	assert.Contains(t, public.body, `<span class="image-author">Bujatt, via Wikimedia Commons</span>`)
	assert.Contains(t, public.body, `<a href="https://creativecommons.org/licenses/by-sa/2.5">CC BY-SA 2.5</a>`)
	assert.True(t, strings.Contains(public.body, `href="https://commons.wikimedia.org/wiki/File:Church_of_Light.JPG">Source</a>`))
}

func TestImageUploadsNeedACurator(t *testing.T) {
	p := newDevPortal(t)
	id := p.createEntry("Church of the Light", 1989)
	p.setDevUser("visitor")
	res := p.upload("/curate/entries/"+itoa(id)+"/images", photo(t, 400, 300, 1), url.Values{"alt": {"x"}, "licence": {"open"}})
	assert.Equal(t, http.StatusForbidden, res.status)
}
