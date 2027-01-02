// Package places finds places by name with Nominatim, OpenStreetMap's search
// service (https://nominatim.org/release-docs/latest/api/Search/).
package places

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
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
	// Without word from Nominatim on how long to stay away, the first pause
	// is the shortest, and each in a row twice the one before.
	shortestPause = time.Minute
	longestPause  = time.Hour
	// Answers are kept this long, and at most so many.
	cacheTime = 24 * time.Hour
	cacheSize = 500
)

// PausedError tells that Nominatim asked to be left alone for a while.
// Nothing is asked until then.
type PausedError struct{ Until time.Time }

func (e *PausedError) Error() string {
	return "places: Nominatim is not asked until " + e.Until.UTC().Format(time.RFC3339)
}

// Finder asks Nominatim, as its usage policy wants: one question at a time
// from the whole portal, with a pause after each, a user agent that names
// the portal, and no question twice within a day. It stays away when told
// to. See https://operations.osmfoundation.org/policies/nominatim/.
type Finder struct {
	endpoint  string
	userAgent string
	client    *http.Client
	// queue holds the state while no one asks. Who takes it out may ask, and
	// puts it back.
	queue chan state
}

type state struct {
	// next is when the next question may be asked.
	next time.Time
	// pausedUntil is set while Nominatim wants to be left alone, and refused
	// counts its refusals in a row.
	pausedUntil time.Time
	refused     int
	answers     map[string]answer
}

type answer struct {
	results []result
	expires time.Time
}

// New returns a Finder that asks the search at endpoint.
func New(endpoint, userAgent string) *Finder {
	f := &Finder{endpoint: endpoint, userAgent: userAgent, client: &http.Client{Timeout: 10 * time.Second}, queue: make(chan state, 1)}
	f.queue <- state{answers: make(map[string]answer)}
	return f
}

// Find returns the places with any of the names, in the names' order, each
// once. Names beyond the first five are left out. Once ctx is done, nothing
// more is asked. The error is a *PausedError while Nominatim wants to be left
// alone.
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

// search waits for its turn and asks for a name, unless the answer is known.
func (f *Finder) search(ctx context.Context, name string) ([]result, error) {
	var s state
	select {
	case s = <-f.queue:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { f.queue <- s }()

	now := time.Now()
	if known, ok := s.answers[name]; ok && now.Before(known.expires) {
		return known.results, nil
	}
	if now.Before(s.pausedUntil) {
		return nil, &PausedError{Until: s.pausedUntil}
	}
	select {
	case <-time.After(s.next.Sub(now)):
	case <-ctx.Done():
	}
	// Both may have happened.
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	results, err := f.ask(ctx, name)
	now = time.Now()
	s.next = now.Add(interval)
	var refusal *refusedError
	if errors.As(err, &refusal) {
		pause := refusal.retryAfter
		if pause <= 0 {
			pause = min(shortestPause<<min(s.refused, 10), longestPause)
		}
		s.refused++
		s.pausedUntil = now.Add(pause)
		return nil, &PausedError{Until: s.pausedUntil}
	}
	if err != nil {
		return nil, err
	}
	s.refused = 0
	if len(s.answers) >= cacheSize {
		clear(s.answers)
	}
	s.answers[name] = answer{results: results, expires: now.Add(cacheTime)}
	return results, nil
}

// refusedError is an answer that asks to stay away, for retryAfter when it
// says how long.
type refusedError struct {
	status     string
	retryAfter time.Duration
}

func (e *refusedError) Error() string { return "asking Nominatim: it answered " + e.status }

// ask asks one question.
func (f *Finder) ask(ctx context.Context, name string) ([]result, error) {
	params := url.Values{"q": {name}, "format": {"jsonv2"}, "limit": {strconv.Itoa(perName)}, "accept-language": {"en"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.endpoint+"?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", f.userAgent)
	res, err := f.client.Do(req)
	if err != nil {
		// Leave out the request's address, which repeats the name.
		var uerr *url.Error
		if errors.As(err, &uerr) {
			err = uerr.Err
		}
		return nil, fmt.Errorf("asking Nominatim: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusForbidden, http.StatusTooManyRequests, http.StatusServiceUnavailable:
		return nil, &refusedError{status: res.Status, retryAfter: retryAfter(res.Header.Get("Retry-After"))}
	default:
		return nil, fmt.Errorf("asking Nominatim: it answered %s", res.Status)
	}
	var results []result
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&results); err != nil {
		return nil, fmt.Errorf("reading Nominatim's answer: %w", err)
	}
	return results, nil
}

// retryAfter reads the header of that name, seconds or a date. It is 0 when
// there is none that makes sense.
func retryAfter(header string) time.Duration {
	if seconds, err := strconv.ParseInt(header, 10, 32); err == nil {
		return time.Duration(seconds) * time.Second
	}
	if date, err := http.ParseTime(header); err == nil {
		return time.Until(date)
	}
	return 0
}
