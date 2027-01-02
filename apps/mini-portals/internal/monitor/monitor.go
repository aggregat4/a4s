// Package monitor finds pages for the portal: on a schedule, by running
// its search queries and reading its trusted feeds, and for one entry, by
// searching for its names ("Find sources"). Found pages are queued as
// submissions, which are drafted like the ones a curator submits.
package monitor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode"

	"github.com/mmcdole/gofeed"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/config"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/fetch"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/search"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/webapi"
)

// maxFeedBytes bounds a feed.
const maxFeedBytes = 5 << 20

// Monitor runs searches. Its zero value is not usable; use New.
type Monitor struct {
	store      *store.Store
	fetcher    *fetch.Fetcher
	searcher   search.Searcher // nil when the portal has no search
	settings   *config.Search  // nil when the portal has no search
	monitoring *config.Monitoring
	finding    *config.Finding
}

// New returns a Monitor for a portal's settings. searcher may be nil when
// the portal does not search.
func New(db *store.Store, fetcher *fetch.Fetcher, searcher search.Searcher, portal config.Portal) *Monitor {
	return &Monitor{store: db, fetcher: fetcher, searcher: searcher, settings: portal.Search,
		monitoring: portal.Monitoring, finding: portal.Finding}
}

// Result says what a search run did.
type Result struct {
	Searches int // queries run and feeds read
	Found    int // addresses found
	Queued   int // pages queued for drafting
	// Problems are why some queries or feeds gave nothing.
	Problems []string
}

// Note sums up the problems for the curator.
func (r Result) Note() string {
	return strings.Join(r.Problems, " ")
}

// Run works one search run.
func (m *Monitor) Run(ctx context.Context, run store.SearchRun) (Result, error) {
	switch run.Kind {
	case store.SearchMonitor:
		if m.monitoring == nil {
			return Result{}, errors.New("The portal's file has no monitoring settings.")
		}
		return m.monitor(ctx, run.ID)
	case store.SearchFind:
		if m.finding == nil || m.searcher == nil {
			return Result{}, errors.New("The portal's file has no finding and search settings.")
		}
		return m.find(ctx, run.ID, run.EntryID)
	}
	return Result{}, fmt.Errorf("unknown search %q", run.Kind)
}

// monitor runs the portal's queries and reads its feeds.
func (m *Monitor) monitor(ctx context.Context, runID int64) (Result, error) {
	var queries []search.Query
	for _, q := range m.monitoring.Queries {
		queries = append(queries, search.Query{Text: q.Query, Language: q.Language, Country: q.Country, Freshness: m.monitoring.Freshness})
	}
	var result Result
	found, err := m.search(ctx, queries, &result)
	if err != nil {
		return result, err
	}
	// Feeds are read whatever became of the searches.
	for _, feed := range m.monitoring.Feeds {
		items, err := m.readFeed(ctx, feed)
		if err != nil {
			if ctx.Err() != nil {
				return result, ctx.Err()
			}
			result.Problems = append(result.Problems, fmt.Sprintf("The feed %s: %v.", feed.URL, err))
			continue
		}
		result.Searches++
		found = append(found, items...)
	}
	return m.queue(ctx, runID, found, m.monitoring.MaxNew, result)
}

// find searches for one entry's title and other names.
func (m *Monitor) find(ctx context.Context, runID, entryID int64) (Result, error) {
	entry, err := m.store.Entry(ctx, entryID)
	if err != nil {
		return Result{}, err
	}
	var queries []search.Query
	for _, name := range append([]string{entry.Title}, entry.Aliases...) {
		if len(queries) == m.finding.Names {
			break
		}
		queries = append(queries, nameQuery(name, m.finding.Context))
	}
	var result Result
	found, err := m.search(ctx, queries, &result)
	if err != nil {
		return result, err
	}
	return m.queue(ctx, runID, found, m.finding.MaxNew, result)
}

// nameQuery searches for a name with the words of its language: a
// Japanese name in Japanese, in Japan.
func nameQuery(name string, context map[string]string) search.Query {
	q := search.Query{Text: name}
	language := ""
	if japanese(name) {
		language = "ja"
		q.Language, q.Country = "ja", "JP"
	}
	words, ok := context[language]
	if !ok && language == "" {
		words = context["en"]
	}
	if words = strings.TrimSpace(words); words != "" {
		q.Text += " " + words
	}
	return q
}

func japanese(s string) bool {
	for _, r := range s {
		if unicode.In(r, unicode.Hiragana, unicode.Katakana, unicode.Han) {
			return true
		}
	}
	return false
}

// search runs queries, best results first in each. A query over the
// budget stops the searching: the rest would be over it too.
func (m *Monitor) search(ctx context.Context, queries []search.Query, result *Result) ([]store.Found, error) {
	if len(queries) > 0 && m.searcher == nil {
		return nil, errors.New("The portal's file has no search settings.")
	}
	// A search that fails is noted, and the run goes on with what else it
	// can read; see queue.
	var found []store.Found
	for _, q := range queries {
		urls, err := m.searcher.Search(ctx, q)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if errors.Is(err, store.ErrOverBudget) {
				result.Problems = append(result.Problems,
					"Paused: searching more would go over this month's monitoring budget.")
				break
			}
			result.Problems = append(result.Problems, fmt.Sprintf("The search %q: %v.", q.Text, err))
			var paused *webapi.PausedError
			if errors.As(err, &paused) {
				break
			}
			continue
		}
		result.Searches++
		for _, u := range urls {
			if m.skips(u) {
				continue
			}
			found = append(found, store.Found{URL: u, FoundBy: fmt.Sprintf("search %q", q.Text)})
		}
	}
	return found, nil
}

// skips tells whether a result is on a site the portal's file leaves out.
func (m *Monitor) skips(raw string) bool {
	if m.settings == nil {
		return false
	}
	u, err := url.Parse(raw)
	return err == nil && m.settings.Skips(u.Hostname())
}

// readFeed reads a feed's items, keeping those that name a match term.
func (m *Monitor) readFeed(ctx context.Context, feed config.Feed) ([]store.Found, error) {
	file, err := m.fetcher.FetchFile(ctx, feed.URL,
		"application/rss+xml, application/atom+xml, application/xml;q=0.9, text/xml;q=0.9", maxFeedBytes)
	if err != nil {
		return nil, err
	}
	parsed, err := gofeed.NewParser().Parse(bytes.NewReader(file.Data))
	if err != nil {
		return nil, fmt.Errorf("not a feed: %w", err)
	}
	base, _ := url.Parse(file.FinalURL)
	name := strings.TrimSpace(parsed.Title)
	if name == "" {
		name = feed.URL
	}
	var found []store.Found
	for _, item := range parsed.Items {
		if !matches(item, feed.Match) {
			continue
		}
		link, err := url.Parse(strings.TrimSpace(item.Link))
		if err != nil || item.Link == "" {
			continue
		}
		if base != nil {
			link = base.ResolveReference(link)
		}
		found = append(found, store.Found{URL: link.String(), FoundBy: fmt.Sprintf("feed %q", name)})
	}
	return found, nil
}

func matches(item *gofeed.Item, terms []string) bool {
	if len(terms) == 0 {
		return true
	}
	text := strings.ToLower(item.Title + " " + item.Description + " " + item.Content)
	for _, term := range terms {
		if term = strings.ToLower(strings.TrimSpace(term)); term != "" && strings.Contains(text, term) {
			return true
		}
	}
	return false
}

// queue cleans the addresses found and queues the new ones. A run that
// could read nothing at all fails.
func (m *Monitor) queue(ctx context.Context, runID int64, found []store.Found, max int, result Result) (Result, error) {
	if result.Searches == 0 && len(result.Problems) > 0 {
		return result, errors.New(result.Note())
	}
	seen := map[string]bool{}
	var clean []store.Found
	for _, f := range found {
		u, ok := Clean(f.URL)
		if !ok || seen[u] {
			continue
		}
		seen[u] = true
		clean = append(clean, store.Found{URL: u, FoundBy: f.FoundBy})
	}
	result.Found = len(clean)
	queued, err := m.store.QueueFound(ctx, runID, takeTurns(clean), max)
	result.Queued = queued
	return result, err
}

// tracking are query parameters that only say where a visitor came from.
var tracking = map[string]bool{"fbclid": true, "gclid": true, "mc_cid": true, "mc_eid": true, "ref_src": true}

// Clean makes a found address comparable with the ones known: without its
// fragment and the parameters that only track visitors. It refuses what is
// not a web address.
func Clean(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", false
	}
	u.Fragment, u.RawFragment = "", ""
	u.Host = strings.ToLower(u.Host)
	if u.RawQuery != "" {
		query := u.Query()
		for key := range query {
			if strings.HasPrefix(strings.ToLower(key), "utm_") || tracking[strings.ToLower(key)] {
				query.Del(key)
			}
		}
		u.RawQuery = query.Encode()
	}
	return u.String(), true
}

// takeTurns orders what was found so that each search and feed has its
// turn: the best of each, then the second best of each, and so on. A run
// queues only so many pages, and one query must not take them all.
func takeTurns(found []store.Found) []store.Found {
	var order []string
	groups := map[string][]store.Found{}
	for _, f := range found {
		if _, ok := groups[f.FoundBy]; !ok {
			order = append(order, f.FoundBy)
		}
		groups[f.FoundBy] = append(groups[f.FoundBy], f)
	}
	turns := make([]store.Found, 0, len(found))
	for round := 0; len(turns) < len(found); round++ {
		for _, by := range order {
			if round < len(groups[by]) {
				turns = append(turns, groups[by][round])
			}
		}
	}
	return turns
}
