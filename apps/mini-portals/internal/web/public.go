package web

import (
	"cmp"
	"errors"
	"html/template"
	"net/http"
	"strconv"
	"time"

	"github.com/gorilla/feeds"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
)

// How many changes /recent and the feed show.
const recentLimit = 50

// publicPage is the data of every public page; each page uses its part.
type publicPage struct {
	Portal    portal
	Groups    []yearGroup
	Thumbs    map[int64]*store.Thumbnail
	Entry     store.Entry
	Resources []store.Resource
	Images    []store.Image
	Changes   []store.Change
	// Located are the entries on the overview map.
	Located []store.Entry
	// Map is set on a page that has a map.
	Map *pageMap
}

type yearGroup struct {
	Label   string
	Entries []store.Entry
}

func (s *server) showIndex(w http.ResponseWriter, r *http.Request) {
	entries, err := s.Store.Entries(r.Context())
	if err != nil {
		s.internalError(w, err)
		return
	}
	// Entries come sorted by year, undated ones last.
	var groups []yearGroup
	for _, e := range entries {
		label := "Undated"
		if e.Year != 0 {
			label = strconv.Itoa(e.Year)
		}
		if len(groups) == 0 || groups[len(groups)-1].Label != label {
			groups = append(groups, yearGroup{Label: label})
		}
		groups[len(groups)-1].Entries = append(groups[len(groups)-1].Entries, e)
	}
	thumbs, err := s.Store.EntryThumbnails(r.Context())
	if err != nil {
		s.internalError(w, err)
		return
	}
	s.renderPublic(w, http.StatusOK, "index", publicPage{Groups: groups, Thumbs: thumbs})
}

// showMap shows where the entries are. Those without a location are left
// out; the index has them.
func (s *server) showMap(w http.ResponseWriter, r *http.Request) {
	entries, err := s.Store.Entries(r.Context())
	if err != nil {
		s.internalError(w, err)
		return
	}
	page := publicPage{}
	for _, e := range entries {
		if len(e.Locations) > 0 {
			page.Located = append(page.Located, e)
		}
	}
	if len(page.Located) > 0 {
		page.Map = s.pageMap(overviewZoom)
	}
	s.renderMapPage(w, r, "map", page)
}

// showEntry shows an entry at /works/{id}/{slug}. Its id is what stays: an
// address with an outdated slug, or none, redirects to the current one.
func (s *server) showEntry(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.notFound(w, r)
		return
	}
	entry, err := s.Store.Entry(r.Context(), id)
	if err == nil && entry.MergedInto != 0 {
		// A merged entry's readers go to the entry it is part of.
		into, err := s.Store.Entry(r.Context(), entry.MergedInto)
		if err == nil && !into.IsDiscarded() {
			http.Redirect(w, r, entryPath(into.ID, into.Slug), http.StatusMovedPermanently)
			return
		}
	}
	if errors.Is(err, store.ErrNotFound) || (err == nil && entry.IsDiscarded()) {
		s.notFound(w, r)
		return
	}
	if err != nil {
		s.internalError(w, err)
		return
	}
	if r.PathValue("slug") != entry.Slug {
		http.Redirect(w, r, entryPath(entry.ID, entry.Slug), http.StatusMovedPermanently)
		return
	}
	resources, err := s.Store.Resources(r.Context(), id)
	if err != nil {
		s.internalError(w, err)
		return
	}
	images, err := s.Store.EntryImages(r.Context(), id, true)
	if err != nil {
		s.internalError(w, err)
		return
	}
	page := publicPage{Entry: entry, Resources: resources, Images: images}
	if len(entry.Locations) > 0 {
		page.Map = s.pageMap(entryZoom)
	}
	s.renderMapPage(w, r, "entry", page)
}

func (s *server) showRecent(w http.ResponseWriter, r *http.Request) {
	changes, err := s.Store.RecentChanges(r.Context(), recentLimit)
	if err != nil {
		s.internalError(w, err)
		return
	}
	s.renderPublic(w, http.StatusOK, "recent", publicPage{Changes: changes})
}

// showFeed offers the recent changes as an Atom feed. A new link points to
// the linked page; a new entry to its page on the portal.
func (s *server) showFeed(w http.ResponseWriter, r *http.Request) {
	changes, err := s.Store.RecentChanges(r.Context(), recentLimit)
	if err != nil {
		s.internalError(w, err)
		return
	}
	feed := &feeds.Feed{
		Title:       s.Title,
		Description: s.Description,
		Link:        &feeds.Link{Href: s.BaseURL + "/"},
		Id:          s.BaseURL + "/recent",
	}
	if len(changes) > 0 {
		feed.Updated = changes[0].At
	} else {
		feed.Updated = time.Unix(0, 0).UTC()
	}
	for _, c := range changes {
		entryURL := s.BaseURL + entryPath(c.EntryID, c.EntrySlug)
		item := &feeds.Item{
			Id:      s.BaseURL + "/recent#change-" + strconv.FormatInt(c.ID, 10),
			Created: c.At,
			Updated: c.At,
		}
		switch c.Kind {
		case "link_added":
			item.Title = c.Title
			item.Link = &feeds.Link{Href: c.URL}
			item.Description = c.Annotation
			item.Content = renderFeedContent(c, entryURL)
		case "image_published":
			item.Title = "New image of " + c.EntryTitle
			item.Link = &feeds.Link{Href: entryURL}
			item.Description = c.Title
			item.Content = renderImageFeedContent(c, s.BaseURL, entryURL)
		default:
			item.Title = "New entry: " + c.Title
			item.Link = &feeds.Link{Href: entryURL}
		}
		feed.Add(item)
	}
	atom, err := feed.ToAtom()
	if err != nil {
		s.internalError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/atom+xml; charset=utf-8")
	_, _ = w.Write([]byte(atom))
}

func renderFeedContent(c store.Change, entryURL string) string {
	var html string
	if c.Annotation != "" {
		html = "<p>" + template.HTMLEscapeString(c.Annotation) + "</p>"
	}
	return html + `<p>Added to <a href="` + template.HTMLEscapeString(entryURL) + `">` + template.HTMLEscapeString(c.EntryTitle) + `</a>.</p>`
}

func renderImageFeedContent(c store.Change, baseURL, entryURL string) string {
	src := baseURL + "/media/" + strconv.FormatInt(c.ImageID, 10) + "/small"
	html := `<p><img src="` + template.HTMLEscapeString(src) + `" alt="` + template.HTMLEscapeString(cmp.Or(c.Title, c.EntryTitle)) + `"></p>`
	if c.Annotation != "" {
		html += "<p>" + template.HTMLEscapeString(c.Annotation) + "</p>"
	}
	return html + `<p>Added to <a href="` + template.HTMLEscapeString(entryURL) + `">` + template.HTMLEscapeString(c.EntryTitle) + `</a>.</p>`
}

func (s *server) notFound(w http.ResponseWriter, _ *http.Request) {
	s.renderPublic(w, http.StatusNotFound, "notfound", publicPage{})
}
