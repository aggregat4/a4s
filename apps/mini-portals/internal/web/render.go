package web

import (
	"bytes"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/microcosm-cc/bluemonday"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"golang.org/x/text/unicode/norm"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/config"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
)

// pages holds one template set per page: the page and its layout.
type pages struct {
	public  map[string]*template.Template
	curator map[string]*template.Template
}

var (
	publicPages = []string{"index", "map", "entry", "recent", "notfound", "forbidden"}
	// pickerPages are the curator pages on which an entry is chosen.
	pickerPages  = []string{"inbox", "images", "edit-entry"}
	curatorPages = []string{"inbox", "entries", "edit-entry", "new-entries", "locations", "images", "sources", "monitoring", "health", "research", "selection"}
)

func parsePages() (*pages, error) {
	funcs := template.FuncMap{
		"markdown":      renderMarkdown,
		"precis":        renderPrecis,
		"workStatus":    workStatus,
		"currentValue":  currentValue,
		"host":          host,
		"date":          formatDate,
		"isoDate":       func(t time.Time) string { return t.UTC().Format(time.RFC3339) },
		"entryPath":     entryPath,
		"linkTitle":     linkTitle,
		"join":          func(lines []string) string { return strings.Join(lines, "\n") },
		"joinLocations": joinLocations,
		"coordinates":   coordinates,
		"mapURL":        mapURL,
		"lang":          scriptLanguage,
		"readable":      readableURL,
		"entryChoice": func(page curatorPage, selected int64) entryChoice {
			return entryChoice{Page: page, Selected: selected}
		},
		"lookupFor": func(page curatorPage, title string) lookupLink {
			return lookupLink{Lookup: page.Lookup, Title: title}
		},
		"imageFields": func(id string, in store.ImageInput) imageFields {
			return imageFields{ID: id, In: in, Licences: store.Licences}
		},
		"licenceLabel": licenceLabel,
	}
	p := &pages{public: map[string]*template.Template{}, curator: map[string]*template.Template{}}
	for _, name := range publicPages {
		t, err := template.New("").Funcs(funcs).ParseFS(templateFS, "templates/public-layout.html", "templates/map-frame.html", "templates/"+name+".html")
		if err != nil {
			return nil, err
		}
		p.public[name] = t
	}
	for _, name := range curatorPages {
		t, err := template.New("").Funcs(funcs).ParseFS(templateFS, "templates/curator-layout.html", "templates/map-frame.html", "templates/"+name+".html")
		if err != nil {
			return nil, err
		}
		p.curator[name] = t
	}
	return p, nil
}

// lookupLink is the data of a link to a web search for an entry.
type lookupLink struct {
	Lookup *config.Lookup // nil for no link
	Title  string
}

// entryChoice is the data of the entry picker on curator forms.
type entryChoice struct {
	Page     curatorPage
	Selected int64
}

// imageFields is the data of the fields describing an image on curator
// forms. ID makes the hints' ids unique on the page.
type imageFields struct {
	ID       string
	In       store.ImageInput
	Licences []string
}

// licenceLabel names a licence status for people.
func licenceLabel(licence string) string {
	switch licence {
	case store.LicenceOpen:
		return "Open licence"
	case store.LicencePermission:
		return "Used with permission"
	case store.LicenceUnknown:
		return "Licence unknown"
	case store.LicenceRestricted:
		return "Restricted"
	}
	return licence
}

// portal describes the portal on every page.
type portal struct {
	Title       string
	Description string
	// HasMap tells whether there is an overview map to link to.
	HasMap bool
	// OpenImages tells whether pictures are searched for with Openverse,
	// whose terms ask for a note.
	OpenImages bool
}

func (s *server) portal() portal {
	return portal{Title: s.Title, Description: s.Description, HasMap: s.Map != nil, OpenImages: s.OpenImages}
}

func (s *server) renderPublic(w http.ResponseWriter, status int, name string, data publicPage) {
	data.Portal = s.portal()
	render(w, status, s.pages.public[name], data)
}

func (s *server) renderCurator(w http.ResponseWriter, r *http.Request, status int, name string, data curatorPage) {
	data.Portal = s.portal()
	data.CanSignOut = s.Auth != nil
	pending, err := s.Store.PendingProposals(r.Context())
	if err != nil {
		s.internalError(w, err)
		return
	}
	data.PendingCount = len(pending)
	entries, err := s.Store.PendingEntryProposals(r.Context())
	if err != nil {
		s.internalError(w, err)
		return
	}
	data.NewEntryCount = len(entries)
	if data.ImageCount, err = s.Store.ProposedImageCount(r.Context()); err != nil {
		s.internalError(w, err)
		return
	}
	if data.LocationCount, err = s.Store.PendingLocationCount(r.Context()); err != nil {
		s.internalError(w, err)
		return
	}
	data.Licences = store.Licences
	data.Monitoring = s.Monitoring
	data.Lookup = s.Lookup
	data.Picker = s.hasPicker && slices.Contains(pickerPages, name)
	if data.Picker && data.Map == nil {
		withPolicy(w, r, scriptPolicy, func(w http.ResponseWriter) { render(w, status, s.pages.curator[name], data) })
		return
	}
	render(w, status, s.pages.curator[name], data)
}

// render executes a page into a buffer and only writes it when that
// succeeded, so a template error gives a clean 500 instead of half a page.
func render(w http.ResponseWriter, status int, t *template.Template, data any) {
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "layout", data); err != nil {
		log.Printf("rendering a page: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}

var (
	// Goldmark leaves out raw HTML and dangerous link targets; bluemonday
	// then keeps only what user content may contain.
	markdown  = goldmark.New(goldmark.WithExtensions(extension.GFM))
	sanitizer = bluemonday.UGCPolicy()
)

func renderMarkdown(source string) template.HTML {
	var buf bytes.Buffer
	if err := markdown.Convert([]byte(source), &buf); err != nil {
		log.Printf("rendering markdown: %v", err)
		return ""
	}
	return template.HTML(sanitizer.SanitizeBytes(buf.Bytes())) //nolint:gosec // sanitized above
}

func host(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return strings.TrimPrefix(u.Hostname(), "www.")
}

func linkTitle(title, rawURL string) string {
	if title != "" {
		return title
	}
	return host(rawURL)
}

// Dates are shown in UTC, so pages do not depend on the server's zone.
func formatDate(t time.Time) string { return t.UTC().Format("2 January 2006") }

func entryPath(id int64, slug string) string {
	return "/works/" + strconv.FormatInt(id, 10) + "/" + slug
}

// slugify makes a readable address part from a title: lower-case ASCII
// letters and digits separated by hyphens. Accents are dropped; a title
// with no Latin letters, such as a Japanese one, gives "entry".
func slugify(title string) string {
	var b strings.Builder
	hyphen := false
	for _, r := range norm.NFKD.String(strings.ToLower(title)) {
		switch {
		case r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r)):
			if hyphen && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(r)
			hyphen = false
		case unicode.Is(unicode.Mn, r):
			// a combining accent, dropped
		default:
			hyphen = true
		}
	}
	slug := b.String()
	if len(slug) > 80 {
		slug = strings.TrimRight(slug[:80], "-")
	}
	if slug == "" {
		return "entry"
	}
	return slug
}

// validSlug tells whether a slug a curator typed is one slugify could make.
func validSlug(slug string) bool {
	return slug != "" && slugify(slug) == slug
}

// webURL checks that raw is an absolute http or https URL.
func webURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("%q is not a web address starting with http:// or https://", raw)
	}
	return u.String(), nil
}

// scriptLanguage guesses a name's language from its script, for its lang
// attribute: "ja" for Japanese kana or kanji, empty when the script does not
// tell.
func scriptLanguage(name string) string {
	for _, r := range name {
		if unicode.In(r, unicode.Hiragana, unicode.Katakana, unicode.Han) {
			return "ja"
		}
	}
	return ""
}

// readableURL shows an address as a person reads it, with percent-encoded
// characters decoded, such as Japanese page names. Links keep the encoded
// form.
func readableURL(raw string) string {
	if decoded, err := url.PathUnescape(raw); err == nil && utf8.ValidString(decoded) {
		return decoded
	}
	return raw
}
