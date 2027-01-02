package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/places"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/webapi"
)

// PlaceFinder finds places by name; places.Finder is one.
type PlaceFinder interface {
	Find(ctx context.Context, names []string) ([]places.Place, error)
}

// findPlaces answers the edit page's script with the places that have one of
// the names asked for.
func (s *server) findPlaces(w http.ResponseWriter, r *http.Request) {
	if s.Places == nil {
		s.notFound(w, r)
		return
	}
	var names []string
	for _, name := range r.URL.Query()["name"] {
		if name = strings.TrimSpace(name); name != "" && utf8.RuneCountInString(name) <= maxTitle {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		http.Error(w, "No name to look for.", http.StatusBadRequest)
		return
	}
	// The request ends when the curator leaves the page, and with it the
	// search; otherwise it gets most of the time the server has to answer.
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	found, err := s.Places.Find(ctx, names)
	var paused *webapi.PausedError
	if errors.As(err, &paused) {
		log.Printf("finding places: %v", err)
		minutes := max(1, int(math.Ceil(time.Until(paused.Until).Minutes())))
		w.Header().Set("Retry-After", strconv.Itoa(60*minutes))
		http.Error(w, fmt.Sprintf("OpenStreetMap's search asks for a pause. Try again in %d min.", minutes), http.StatusServiceUnavailable)
		return
	}
	if err != nil {
		if r.Context().Err() == nil {
			log.Printf("finding places: %v", err)
		}
		http.Error(w, "The search did not work. Try again later.", http.StatusBadGateway)
		return
	}
	if found == nil {
		found = []places.Place{}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err := json.NewEncoder(w).Encode(found); err != nil {
		log.Printf("finding places: %v", err)
	}
}
