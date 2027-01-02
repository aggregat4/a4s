// Package places finds places by name with Nominatim, OpenStreetMap's search
// service (https://nominatim.org/release-docs/latest/api/Search/).
package places

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/webapi"
)

// Place is a place in OpenStreetMap.
type Place struct {
	Name string `json:"name"`
	// Address says where it is, from its name to its country.
	Address   string  `json:"address"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

const (
	// maxNames bounds the names asked for at once, as each takes its time.
	maxNames = 5
	perName  = 5
	// interval is the pause between two questions; the policy allows one a
	// second.
	interval = 1500 * time.Millisecond
	// Answers are kept this long, and at most so many.
	cacheTime = 24 * time.Hour
	cacheSize = 500
)

// Finder asks Nominatim, as its usage policy wants: one question at a time
// from the whole portal, with a pause after each, a user agent that names
// the portal, and no question twice within a day. It stays away when told
// to. See https://operations.osmfoundation.org/policies/nominatim/.
type Finder struct {
	endpoint string
	api      *webapi.Client
	// answers holds the known answers while no one asks. Who takes them out
	// may ask, and puts them back.
	answers chan map[string]answer
}

type answer struct {
	results []result
	expires time.Time
}

// New returns a Finder that asks the search at endpoint.
func New(endpoint, userAgent string) *Finder {
	return newFinder(endpoint, webapi.Options{UserAgent: userAgent})
}

func newFinder(endpoint string, options webapi.Options) *Finder {
	options.Service, options.Timeout, options.Interval, options.Wary = "Nominatim", 10*time.Second, interval, true
	f := &Finder{endpoint: endpoint, api: webapi.New(options), answers: make(chan map[string]answer, 1)}
	f.answers <- make(map[string]answer)
	return f
}

// Find returns the places with any of the names, in the names' order, each
// once. Names beyond the first five are left out. Once ctx is done, nothing
// more is asked. The error is a *webapi.PausedError while Nominatim wants to
// be left alone.
func (f *Finder) Find(ctx context.Context, names []string) ([]Place, error) {
	var places []Place
	known := make(map[string]bool)
	for _, name := range names[:min(len(names), maxNames)] {
		found, err := f.search(ctx, name)
		if err != nil {
			return nil, err
		}
		for _, r := range found {
			id := r.Type + strconv.FormatInt(r.ID, 10)
			if known[id] {
				continue
			}
			known[id] = true
			places = append(places, Place{Name: r.Name, Address: r.DisplayName, Latitude: r.Latitude, Longitude: r.Longitude})
		}
	}
	return places, nil
}

type result struct {
	Type        string  `json:"osm_type"`
	ID          int64   `json:"osm_id"`
	Name        string  `json:"name"`
	DisplayName string  `json:"display_name"`
	Latitude    float64 `json:"lat,string"`
	Longitude   float64 `json:"lon,string"`
}

// search asks for a name, unless the answer is known.
func (f *Finder) search(ctx context.Context, name string) ([]result, error) {
	var answers map[string]answer
	select {
	case answers = <-f.answers:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { f.answers <- answers }()

	if known, ok := answers[name]; ok && time.Now().Before(known.expires) {
		return known.results, nil
	}
	results, err := f.ask(ctx, name)
	if err != nil {
		return nil, err
	}
	if len(answers) >= cacheSize {
		clear(answers)
	}
	answers[name] = answer{results: results, expires: time.Now().Add(cacheTime)}
	return results, nil
}

// ask asks one question.
func (f *Finder) ask(ctx context.Context, name string) ([]result, error) {
	params := url.Values{"q": {name}, "format": {"jsonv2"}, "limit": {strconv.Itoa(perName)}, "accept-language": {"en"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.endpoint+"?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	body, err := f.api.Do(req, 1<<20)
	if err != nil {
		return nil, err
	}
	var results []result
	if err := json.Unmarshal(body, &results); err != nil {
		return nil, fmt.Errorf("reading Nominatim's answer: %w", err)
	}
	return results, nil
}
