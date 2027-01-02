// Package web serves a portal's public pages and its curator UI.
//
// Public pages need no sign-in. Everything under /curate needs a signed-in
// curator: the OpenID Provider signs people in, and Config.Curators lists the
// subjects that may curate. In dev mode the user comes from the a4_dev_user
// cookie, as in the other A4S apps.
package web

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/config"
	"io/fs"
	"log"
	"net/http"
	"strings"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/imaging"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
	"github.com/aggregat4/a4s/pkg/auth/session"
	"github.com/aggregat4/a4s/pkg/httpserver"
	"github.com/aggregat4/a4s/web/styles"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

//go:embed theme
var defaultThemeFS embed.FS

// Pages load styles, images and fonts only from the portal itself and run
// no scripts, except those with a map or an entry picker (see client.go). Images in posts are imported into the portal, never linked.
const contentSecurityPolicy = "default-src 'self'; script-src 'none'; object-src 'none'; " +
	"base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// Config is what a portal's server needs.
type Config struct {
	Store   *store.Store
	Version string
	// Title and Description describe the portal, on its pages and its feed.
	Title       string
	Description string
	// BaseURL is the portal's public address without a trailing slash,
	// such as https://ando.example.org. The feed links to it.
	BaseURL string
	// Theme holds the portal's theme.css and anything it refers to. Nil
	// means the plain theme built into the binary.
	Theme fs.FS
	// Map is the background of the maps, nil for a portal without maps.
	// Client holds the script and stylesheet that draw them.
	Map    *config.Map
	Client fs.FS
	// Places finds places by name for curators, nil for a portal that
	// names no search.
	Places PlaceFinder
	// Lookup is the web search that curators are linked to, nil for none.
	Lookup *config.Lookup
	// Curators are the users who may curate: OIDC subjects, or the dev
	// user in dev mode.
	Curators []string
	// Auth signs curators in. Nil means dev mode, where DevUser is the
	// user unless the a4_dev_user cookie names another.
	Auth    *session.Manager
	DevUser string
	// Wake tells the submission worker that a URL was queued. Nil when no
	// worker runs, as in tests that work submissions themselves.
	Wake chan<- struct{}
	// Drafting tells whether a model drafts submissions; Currency and
	// MonthlyBudget (in millionths) are what it may spend.
	Drafting bool
	// Seeding tells whether the portal can seed its catalog from Wikidata.
	Seeding bool
	// CommonsCategory is the category on Wikimedia Commons whose
	// subcategories are works to propose; empty for none.
	CommonsCategory string
	// Monitoring is what the portal looks at on a schedule, nil when it
	// does not, and Finding tells whether a curator can search for an
	// entry's sources. MonitoringBudget (in millionths) is what they may
	// spend.
	Monitoring       *config.Monitoring
	Finding          bool
	MonitoringBudget int64
	// SkipSites are the sites whose search results are left out.
	SkipSites []string
	// Researching tells whether curators can research entries, each at
	// most ResearchCost, and have posts and annotations drafted, at most
	// PostCost and AnnotationCost each; CurationBudget (in millionths) is
	// what that work may spend.
	Researching    bool
	ResearchCost   int64
	PostCost       int64
	AnnotationCost int64
	CurationBudget int64
	// Describing tells whether a model drafts the descriptions of images
	// that wait for review.
	Describing bool
	// OpenImages tells whether the portal searches Openverse for openly
	// licensed pictures.
	OpenImages bool
	// ImageLimits bound uploaded images, and set the sizes kept.
	ImageLimits   imaging.Limits
	Currency      string
	MonthlyBudget int64
}

type server struct {
	Config
	curators map[string]bool
	pages    *pages
	// mapPolicy is the Content-Security-Policy of the public pages with a
	// map, and curatorPolicy that of the curator pages with one.
	mapPolicy, curatorPolicy string
	// hasPicker tells whether the client has the script of entry pickers.
	hasPicker bool
}

// NewHandler returns the portal's HTTP handler.
func NewHandler(cfg Config) (http.Handler, error) {
	if cfg.Store == nil {
		return nil, errors.New("web: a store is required")
	}
	if cfg.ImageLimits.MaxBytes == 0 {
		cfg.ImageLimits = imaging.DefaultLimits
	}
	if cfg.Theme == nil {
		theme, err := fs.Sub(defaultThemeFS, "theme")
		if err != nil {
			return nil, err
		}
		cfg.Theme = theme
	}
	pages, err := parsePages()
	if err != nil {
		return nil, err
	}
	s := &server{Config: cfg, curators: map[string]bool{}, pages: pages}
	for _, c := range cfg.Curators {
		if c = strings.TrimSpace(c); c != "" {
			s.curators[c] = true
		}
	}
	if cfg.Auth == nil {
		if s.DevUser == "" {
			s.DevUser = "dev-user"
		}
		s.curators[s.DevUser] = true
	}

	mux := http.NewServeMux()
	if err := s.routes(mux); err != nil {
		return nil, err
	}

	if cfg.Auth == nil {
		return Protect(session.DevUserMiddleware(s.DevUser)(mux)), nil
	}
	mux.Handle("GET /auth/callback", cfg.Auth.CallbackHandler())
	mux.Handle("POST /auth/logout", cfg.Auth.LogoutHandler())
	return cfg.Auth.OIDCMiddleware(isPublic)(Protect(cfg.Auth.WithUser(mux))), nil
}

// Protect rejects cross-origin requests that are not safe (POST and so on),
// since no endpoint is called by other sites, and sets the security headers
// of every response.
func Protect(next http.Handler) http.Handler {
	return httpserver.SecurityHeaders(contentSecurityPolicy, http.NewCrossOriginProtection().Handler(next))
}

// isPublic tells the sign-in middleware which requests need no sign-in:
// everything but the curator UI.
func isPublic(r *http.Request) bool {
	return r.URL.Path != "/curate" && !strings.HasPrefix(r.URL.Path, "/curate/")
}

// manifest describes the portal to phones that add it to their home screen.
func (s *server) manifest() ([]byte, error) {
	type icon struct {
		Src     string `json:"src"`
		Sizes   string `json:"sizes"`
		Type    string `json:"type"`
		Purpose string `json:"purpose"`
	}
	body, err := json.Marshal(struct {
		Name     string `json:"name"`
		StartURL string `json:"start_url"`
		Display  string `json:"display"`
		Icons    []icon `json:"icons"`
	}{s.Title, "/", "browser", []icon{
		{"/static/icon-192.png", "192x192", "image/png", "any maskable"},
		{"/static/icon-512.png", "512x512", "image/png", "any maskable"},
	}})
	if err != nil {
		return nil, fmt.Errorf("web: manifest: %w", err)
	}
	return body, nil
}

func (s *server) routes(mux *http.ServeMux) error {
	static, err := fs.Sub(staticFS, "static")
	if err != nil {
		return err
	}
	for prefix, fsys := range map[string]fs.FS{"/static/": static, "/shared/": styles.FS, "/theme/": s.Theme} {
		loaded, err := loadAssets(fsys)
		if err != nil {
			return err
		}
		if prefix == "/theme/" {
			if _, ok := loaded["theme.css"]; !ok {
				return errors.New("web: the theme has no theme.css")
			}
		}
		mux.HandleFunc("GET "+prefix+"{path...}", loaded.serve)
	}

	client, err := s.loadClient()
	if err != nil {
		return err
	}
	mux.HandleFunc("GET /client/{path...}", client.serve)
	if s.Map != nil {
		mux.HandleFunc("GET /map", s.showMap)
	}

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok\n"))
	})
	versionBody, err := json.Marshal(map[string]string{"version": s.Version})
	if err != nil {
		return fmt.Errorf("web: version: %w", err)
	}
	mux.HandleFunc("GET /version", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(versionBody)
	})

	manifestBody, err := s.manifest()
	if err != nil {
		return err
	}
	mux.HandleFunc("GET /manifest.json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(manifestBody)
	})

	mux.HandleFunc("GET /{$}", s.showIndex)
	mux.HandleFunc("GET /works/{id}", s.showEntry)
	mux.HandleFunc("GET /works/{id}/{slug}", s.showEntry)
	mux.HandleFunc("GET /media/{id}", s.serveMedia)
	mux.HandleFunc("GET /media/{id}/{size}", s.serveMedia)
	mux.HandleFunc("GET /recent", s.showRecent)
	mux.HandleFunc("GET /feed.xml", s.showFeed)
	mux.HandleFunc("GET /", s.notFound)

	mux.HandleFunc("GET /curate", s.curator(s.showInbox))
	mux.HandleFunc("POST /curate/proposals", s.curator(s.createProposal))
	mux.HandleFunc("POST /curate/proposals/{id}/approve", s.curator(s.approveProposal))
	mux.HandleFunc("POST /curate/proposals/{id}/reject", s.curator(s.rejectProposal))
	mux.HandleFunc("POST /curate/proposals/{id}/new-entry", s.curator(s.approveProposalAsNewEntry))
	mux.HandleFunc("GET /curate/entries", s.curator(s.showEntries))
	mux.HandleFunc("POST /curate/entries", s.curator(s.createEntry))
	mux.HandleFunc("GET /curate/entries/{id}", s.curator(s.showEditEntry))
	mux.HandleFunc("POST /curate/entries/{id}", s.curator(s.updateEntry))
	mux.HandleFunc("POST /curate/entries/{id}/links", s.curator(s.addLink))
	mux.HandleFunc("POST /curate/entries/{id}/discard", s.curator(s.discardEntry))
	mux.HandleFunc("POST /curate/entries/{id}/restore", s.curator(s.restoreEntry))
	mux.HandleFunc("POST /curate/entries/{id}/merge", s.curator(s.mergeEntry))
	mux.HandleFunc("POST /curate/entries/{id}/verify", s.curator(s.verifyEntry))
	mux.HandleFunc("POST /curate/entries/{id}/research", s.curator(s.researchEntry))
	mux.HandleFunc("GET /curate/research/{id}", s.curator(s.showResearch))
	mux.HandleFunc("POST /curate/research", s.curator(s.researchSelection))
	mux.HandleFunc("POST /curate/entries/{id}/post-drafts", s.curator(s.draftPost))
	mux.HandleFunc("POST /curate/post-drafts", s.curator(s.draftPosts))
	mux.HandleFunc("POST /curate/post-drafts/{id}/approve", s.curator(s.approvePostDraft))
	mux.HandleFunc("POST /curate/post-drafts/{id}/reject", s.curator(s.rejectPostDraft))
	mux.HandleFunc("POST /curate/research/{id}/apply", s.curator(s.applyCorrections))
	mux.HandleFunc("POST /curate/links/{id}/redraft", s.curator(s.redraftAnnotation))
	mux.HandleFunc("POST /curate/links/{id}/keep", s.curator(s.keepAnnotation))
	mux.HandleFunc("POST /curate/entries/{id}/keep-post", s.curator(s.keepPost))
	mux.HandleFunc("POST /curate/annotation-drafts", s.curator(s.redraftAnnotations))
	mux.HandleFunc("POST /curate/annotation-drafts/{id}/approve", s.curator(s.approveAnnotationDraft))
	mux.HandleFunc("POST /curate/annotation-drafts/{id}/reject", s.curator(s.rejectAnnotationDraft))
	mux.HandleFunc("POST /curate/entries/{id}/unverify", s.curator(s.unverifyEntry))
	mux.HandleFunc("POST /curate/entries/{id}/distinct", s.curator(s.markDistinct))
	mux.HandleFunc("POST /curate/links/{id}", s.curator(s.updateLink))
	mux.HandleFunc("POST /curate/links/{id}/delete", s.curator(s.deleteLink))
	mux.HandleFunc("POST /curate/links/{id}/move", s.curator(s.moveLink))
	mux.HandleFunc("POST /curate/entries/{id}/images", s.curatorUpload(s.uploadImage))
	mux.HandleFunc("POST /curate/entries/{id}/image-imports", s.curator(s.importImages))
	mux.HandleFunc("GET /curate/media/{id}", s.curator(s.serveCuratorMedia))
	mux.HandleFunc("GET /curate/media/{id}/{size}", s.curator(s.serveCuratorMedia))
	mux.HandleFunc("GET /curate/images", s.curator(s.showImages))
	if s.OpenImages {
		mux.HandleFunc("POST /curate/entries/{id}/open-images", s.curator(s.findOpenImages))
		mux.HandleFunc("POST /curate/images/open", s.curator(s.findOpenImagesForBare))
	}
	mux.HandleFunc("POST /curate/images/{id}", s.curator(s.updateImage))
	mux.HandleFunc("POST /curate/images/{id}/delete", s.curator(s.deleteImage))
	mux.HandleFunc("POST /curate/images/{id}/move", s.curator(s.moveImage))
	mux.HandleFunc("POST /curate/images/{id}/approve", s.curator(s.approveImage))
	mux.HandleFunc("POST /curate/images/{id}/reject", s.curator(s.rejectImage))
	mux.HandleFunc("GET /curate/new-entries", s.curator(s.showNewEntries))
	mux.HandleFunc("POST /curate/seed", s.curator(s.seedCatalog(store.SeedWorks, s.Seeding)))
	mux.HandleFunc("POST /curate/seed/commons", s.curator(s.seedCatalog(store.SeedCommons, s.CommonsCategory != "")))
	mux.HandleFunc("GET /curate/places", s.curator(s.findPlaces))
	mux.HandleFunc("GET /curate/locations", s.curator(s.showLocations))
	mux.HandleFunc("POST /curate/locations/find", s.curator(s.findLocations))
	mux.HandleFunc("POST /curate/location-proposals/approve", s.curator(s.approveLocations))
	mux.HandleFunc("POST /curate/location-proposals/{id}/reject", s.curator(s.rejectLocation))
	mux.HandleFunc("POST /curate/entry-proposals/{id}/approve", s.curator(s.approveEntryProposal))
	mux.HandleFunc("POST /curate/entry-proposals/{id}/reject", s.curator(s.rejectEntryProposal))
	mux.HandleFunc("POST /curate/entries/{id}/find-sources", s.curator(s.findSources))
	mux.HandleFunc("GET /curate/sources", s.curator(s.showSources))
	mux.HandleFunc("GET /curate/monitoring", s.curator(s.showMonitoring))
	mux.HandleFunc("GET /curate/health", s.curator(s.showHealth))
	mux.HandleFunc("POST /curate/monitoring", s.curator(s.monitorNow))
	mux.HandleFunc("GET /curate/submit", s.curator(s.showSubmit))
	mux.HandleFunc("POST /curate/submissions", s.curator(s.submitURL))
	mux.HandleFunc("POST /curate/submissions/{id}/retry", s.curator(s.retrySubmission))
	mux.HandleFunc("POST /curate/submissions/{id}/dismiss", s.curator(s.dismissSubmission))
	return nil
}

// curator lets only curators through. Signing in happens before: the
// sign-in middleware sends anyone signed out to the OpenID Provider.
func (s *server) curator(next http.HandlerFunc) http.HandlerFunc {
	// Form posts are small; a post is the longest of them.
	return s.curatorLimited(1<<20, next)
}

// curatorUpload lets curators upload a file as large as an image may be.
func (s *server) curatorUpload(next http.HandlerFunc) http.HandlerFunc {
	return s.curatorLimited(s.ImageLimits.MaxBytes+1<<20, next)
}

func (s *server) curatorLimited(limit int64, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := session.UserIDFromContext(r.Context())
		if !ok || !s.curators[user] {
			s.renderPublic(w, http.StatusForbidden, "forbidden", publicPage{})
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		next(w, r)
	}
}

func (s *server) internalError(w http.ResponseWriter, err error) {
	log.Printf("internal server error: %v", err)
	http.Error(w, "Internal Server Error", http.StatusInternalServerError)
}
