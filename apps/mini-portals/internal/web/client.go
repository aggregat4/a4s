package web

import (
	"embed"
	"errors"
	"io/fs"
	"net/http"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/config"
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
	// Curator is a map to check and place locations on. Its tiles are
	// images, those of the others vector tiles.
	Curator bool
	Tiles   string
	MaxZoom int
	// Closest is the zoom a map of one place opens at.
	Closest int
	// policy is the Content-Security-Policy of the page.
	policy string
	// Search offers to find places by name.
	Search bool
}

// pickerScript makes entry pickers searchable.
const pickerScript = "entry-picker.js"

// scriptPolicy is the policy of a page that runs the portal's own script and
// reads from no other site.
const scriptPolicy = "default-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

const (
	// entryZoom shows a building among its streets.
	entryZoom = 16
	// curatorZoom shows which building a point is on, and its name.
	curatorZoom = 17
	// curatorMaxZoom is the deepest zoom of the curators' tiles.
	curatorMaxZoom = 19
	// overviewZoom shows a town, when a portal's works are all in one.
	overviewZoom = 12
)

func (s *server) pageMap(closest int) *pageMap {
	if s.Map == nil {
		return nil
	}
	return &pageMap{Tiles: s.Map.Tiles, MaxZoom: s.Map.MaxZoom, Closest: closest, policy: s.mapPolicy}
}

// curatorMap is the map that curators check and place locations on. The
// public maps are quiet, and their tiles lack the names of many buildings;
// this one names all it can.
func (s *server) curatorMap() *pageMap {
	if s.Map == nil {
		return nil
	}
	return &pageMap{Tiles: s.Map.CuratorTiles, Curator: true, MaxZoom: curatorMaxZoom, Closest: curatorZoom, policy: s.curatorPolicy, Search: s.Places != nil}
}

// mapPolicy is the policy of a page with a map: unlike the others, it runs
// the portal's own script, which reads tiles from their server.
func mapPolicy(tiles string) (string, error) {
	origin, err := config.TileOrigin(tiles)
	if err != nil {
		return "", err
	}
	return "default-src 'self'; connect-src 'self' " + origin + "; object-src 'none'; " +
		"base-uri 'none'; form-action 'self'; frame-ancestors 'none'", nil
}

// loadClient reads the client, and sets the policies of the pages that run
// its scripts. Only maps need it: entry pickers work without their script.
func (s *server) loadClient() (assets, error) {
	var client assets
	var err error
	if s.Client != nil {
		if client, err = loadAssets(s.Client); err != nil {
			return nil, err
		}
	}
	_, s.hasPicker = client[pickerScript]
	if s.Map == nil {
		return client, nil
	}
	if s.mapPolicy, err = mapPolicy(s.Map.Tiles); err != nil {
		return nil, err
	}
	if s.curatorPolicy, err = mapPolicy(s.Map.CuratorTiles); err != nil {
		return nil, err
	}
	if s.Client == nil {
		return nil, errors.New("web: a portal with a map needs the map client")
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
	if m == nil {
		render(w)
		return
	}
	withPolicy(w, r, m.policy, render)
}

// withPolicy renders a page with a policy of its own, set over the one that
// Protect set.
func withPolicy(w http.ResponseWriter, r *http.Request, policy string, render func(http.ResponseWriter)) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { render(w) })
	httpserver.SecurityHeaders(policy, handler).ServeHTTP(w, r)
}
