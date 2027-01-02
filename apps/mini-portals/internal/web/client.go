package web

import (
	"embed"
	"errors"
	"io/fs"
	"net/http"

	"github.com/aggregat4/a4s/pkg/httpserver"
)

//go:embed all:client
var embeddedClient embed.FS

// EmbeddedClient is the map client the binary was built with. It is empty
// unless the binary was packaged for a release.
func EmbeddedClient() fs.FS {
	client, err := fs.Sub(embeddedClient, "client")
	if err != nil {
		panic(err) // The directory is part of the source tree.
	}
	return client
}

// pageMap is a map on a page, as its template needs it.
type pageMap struct {
	Tiles   string
	MaxZoom int
	// Closest is the zoom a map of one place opens at.
	Closest int
}

const (
	// entryZoom shows a building among its streets.
	entryZoom = 16
	// reviewZoom shows which building a point is on.
	reviewZoom = 17
	// overviewZoom shows a town, when a portal's works are all in one.
	overviewZoom = 12
)

func (s *server) pageMap(closest int) *pageMap {
	if s.Map == nil {
		return nil
	}
	return &pageMap{Tiles: s.Map.Tiles, MaxZoom: s.Map.MaxZoom, Closest: closest}
}

// loadClient reads the map client, and sets the policy of the pages with a
// map: unlike the others, they run the portal's own script, which reads
// tiles from the tile server.
func (s *server) loadClient() (assets, error) {
	origin, err := s.Map.Origin()
	if err != nil {
		return nil, err
	}
	s.mapPolicy = "default-src 'self'; connect-src 'self' " + origin + "; object-src 'none'; " +
		"base-uri 'none'; form-action 'self'; frame-ancestors 'none'"
	if s.Client == nil {
		return nil, errors.New("web: a portal with a map needs the map client")
	}
	client, err := loadAssets(s.Client)
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"map.js", "map-base.css"} {
		if _, ok := client[name]; !ok {
			return nil, errors.New("web: the map client has no " + name + " (build it, or set MINIPORTALS_CLIENT_DIR)")
		}
	}
	return client, nil
}

// renderMapPage renders a public page that has a map when page.Map is set.
func (s *server) renderMapPage(w http.ResponseWriter, r *http.Request, name string, page publicPage) {
	s.withMap(w, r, page.Map, func(w http.ResponseWriter) { s.renderPublic(w, http.StatusOK, name, page) })
}

// withMap renders a page with the policy it needs when it has a map.
func (s *server) withMap(w http.ResponseWriter, r *http.Request, m *pageMap, render func(http.ResponseWriter)) {
	handler := http.Handler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { render(w) }))
	if m != nil {
		// Set again, over the headers Protect set.
		handler = httpserver.SecurityHeaders(s.mapPolicy, handler)
	}
	handler.ServeHTTP(w, r)
}
