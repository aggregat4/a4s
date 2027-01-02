package web

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/commons"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/draft"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
)

// sourceGroup is the sources the portal uses for one purpose.
type sourceGroup struct {
	ID      string
	Title   string
	Sources []source
}

// source is a place proposals come from.
type source struct {
	Name string
	URL  string // its site; empty for curators' own work
	Does string
	Runs []sourceRun
	// Reviews say what became of what it proposed.
	Reviews []sourceReview
	// Page is where curators use it, in the words of PageLabel.
	Page      string
	PageLabel string
	Spent     string
}

// sourceRun is the latest run of one kind.
type sourceRun struct {
	Label   string
	State   string // "queued", "working", "done" or "failed"; empty for none yet
	Updated time.Time
	// Did is what a run that ended did, and Error why it or parts of it
	// failed.
	Did   string
	Error string
}

type sourceReview struct {
	What string
	store.ReviewCount
}

// showSources shows where proposals come from, how each source's latest run
// went, and how much of what it proposes curators keep.
func (s *server) showSources(w http.ResponseWriter, r *http.Request) {
	groups, err := s.sources(r.Context())
	if err != nil {
		s.internalError(w, err)
		return
	}
	s.renderCurator(w, r, http.StatusOK, "sources", curatorPage{Sources: groups})
}

func (s *server) sources(ctx context.Context) ([]sourceGroup, error) {
	counts, err := s.Store.ReviewCounts(ctx)
	if err != nil {
		return nil, err
	}
	reviews := func(from string, what ...string) []sourceReview {
		var list []sourceReview
		for _, w := range what {
			list = append(list, sourceReview{What: w, ReviewCount: counts[store.ReviewKey{What: w, Source: from}]})
		}
		return list
	}

	var entries, details, links, pictures []source
	if s.Seeding {
		works, err := s.seedRun(ctx, store.SeedWorks, "work", "works")
		if err != nil {
			return nil, err
		}
		entries = append(entries, source{
			Name: "Wikidata", URL: "https://www.wikidata.org/",
			Does: "Lists the portal's works, with their names, years, locations, Wikipedia articles and pictures.",
			Runs: []sourceRun{works}, Reviews: reviews(store.FromWikidata, store.ProposesEntries),
			Page: "/curate/new-entries", PageLabel: "Propose works",
		})
		locations, err := s.seedRun(ctx, store.SeedLocations, "location", "locations")
		if err != nil {
			return nil, err
		}
		details = append(details, source{
			Name: "Wikidata", URL: "https://www.wikidata.org/",
			Does: "Gives the locations of works that have none.",
			Runs: []sourceRun{locations}, Reviews: reviews(store.FromWikidata, store.ProposesLocations),
			Page: "/curate/locations", PageLabel: "Look up locations",
		})
	}
	if s.CommonsCategory != "" {
		works, err := s.seedRun(ctx, store.SeedCommons, "work", "works")
		if err != nil {
			return nil, err
		}
		entries = append(entries, source{
			Name: "Wikimedia Commons", URL: commons.CategoryURL(s.CommonsCategory),
			Does: "Has a category for each work, also for some that Wikidata does not list.",
			Runs: []sourceRun{works}, Reviews: reviews(store.FromCommons, store.ProposesEntries),
			Page: "/curate/new-entries", PageLabel: "Propose works",
		})
	}
	if s.Places != nil {
		details = append(details, source{
			Name: "Nominatim", URL: "https://nominatim.org/",
			Does: "Finds places by name in OpenStreetMap while a curator edits an entry. It only answers then, so there are no runs to show.",
		})
	}

	monitoring, err := s.searchRun(ctx, store.SearchMonitor, "Monitoring")
	if err != nil {
		return nil, err
	}
	if s.Finding || (s.Monitoring != nil && len(s.Monitoring.Queries) > 0) {
		search := source{
			Name: "Brave Search", URL: "https://brave.com/search/api/",
			Does:    "Finds pages on a schedule and for an entry a curator picks. The portal reads each page itself.",
			Reviews: reviews(store.FromSearch, store.ProposesLinks, store.ProposesEntries),
		}
		if s.Monitoring != nil && len(s.Monitoring.Queries) > 0 {
			search.Runs = append(search.Runs, monitoring)
			search.Page, search.PageLabel = "/curate/monitoring", "Searches and latest runs"
		}
		if s.Finding {
			finding, err := s.searchRun(ctx, store.SearchFind, "Find sources")
			if err != nil {
				return nil, err
			}
			search.Runs = append(search.Runs, finding)
		}
		spent, err := s.Store.MonthSpent(ctx, store.MonitoringPurposes...)
		if err != nil {
			return nil, err
		}
		search.Spent = draft.FormatMoney(spent, s.Currency) + " of " + draft.FormatMoney(s.MonitoringBudget, s.Currency)
		links = append(links, search)
	}
	if s.Monitoring != nil && len(s.Monitoring.Feeds) > 0 {
		links = append(links, source{
			Name: "Feeds", Does: "Gives the new items of the sites the portal follows, read with each monitoring run.",
			Runs: []sourceRun{monitoring}, Reviews: reviews(store.FromFeed, store.ProposesLinks, store.ProposesEntries),
			Page: "/curate/monitoring", PageLabel: "Feeds and latest runs",
		})
	}
	links = append(links, source{
		Name: "Curators", Does: "Submit pages in the inbox or with the bookmarklet.",
		Reviews: reviews(store.FromCurator, store.ProposesLinks, store.ProposesEntries),
		Page:    "/curate", PageLabel: "Submit a page",
	})

	if s.OpenImages {
		run, err := s.importRun(ctx, store.ImportOpenverse)
		if err != nil {
			return nil, err
		}
		pictures = append(pictures, source{
			Name: "Openverse", URL: "https://openverse.org/",
			Does: "Searches Flickr, Wikimedia Commons and other sites for openly licensed pictures with an entry's name.",
			Runs: []sourceRun{run}, Reviews: reviews(store.ImportOpenverse, store.ProposesImages),
			Page: "/curate/images", PageLabel: "Search for pictures",
		})
	}
	run, err := s.importRun(ctx, store.ImportCommons)
	if err != nil {
		return nil, err
	}
	pictures = append(pictures, source{
		Name: "Wikimedia Commons", URL: "https://commons.wikimedia.org/",
		Does: "Gives pictures from a work's category, with their photographers and licences.",
		Runs: []sourceRun{run}, Reviews: reviews(store.ImportCommons, store.ProposesImages),
		Page: "/curate/entries", PageLabel: "Choose an entry",
	})
	run, err = s.importRun(ctx, store.ImportAddress)
	if err != nil {
		return nil, err
	}
	pictures = append(pictures, source{
		Name: "Pages and files", Does: "Pictures on linked pages, at addresses curators give, and those Wikidata names.",
		Runs: []sourceRun{run}, Reviews: reviews(store.ImportAddress, store.ProposesImages),
		Page: "/curate/entries", PageLabel: "Choose an entry",
	})

	var groups []sourceGroup
	for _, g := range []sourceGroup{
		{"entries", "Finding entries", entries},
		{"details", "Filling in entries", details},
		{"links", "Finding links", links},
		{"pictures", "Finding pictures", pictures},
	} {
		if len(g.Sources) > 0 {
			groups = append(groups, g)
		}
	}
	return groups, nil
}

func (s *server) seedRun(ctx context.Context, kind, one, many string) (sourceRun, error) {
	run, ok, err := s.Store.LatestSeedRun(ctx, kind)
	if err != nil || !ok {
		return sourceRun{}, err
	}
	return sourceRun{State: run.State, Updated: run.Updated, Error: run.Error,
		Did: fmt.Sprintf("Found %s, %d new.", quantity(run.Found, one, many), run.Proposed)}, nil
}

func (s *server) searchRun(ctx context.Context, kind, label string) (sourceRun, error) {
	runs, err := s.Store.SearchRuns(ctx, kind, 0, 1)
	if err != nil || len(runs) == 0 {
		return sourceRun{Label: label}, err
	}
	run := runs[0]
	return sourceRun{Label: label, State: run.State, Updated: run.Updated, Error: run.Error,
		Did: fmt.Sprintf("Found %s, %d new.", quantity(run.Found, "page", "pages"), run.Queued)}, nil
}

func (s *server) importRun(ctx context.Context, from string) (sourceRun, error) {
	imp, waiting, ok, err := s.Store.LatestImageImport(ctx, from)
	if err != nil {
		return sourceRun{}, err
	}
	if !ok {
		if waiting > 0 {
			return sourceRun{State: "queued"}, nil
		}
		return sourceRun{}, nil
	}
	entry, err := s.Store.Entry(ctx, imp.EntryID)
	if err != nil {
		return sourceRun{}, err
	}
	did := fmt.Sprintf("Proposed %s for %s.", quantity(imp.Proposed, "picture", "pictures"), entry.Title)
	if imp.State == "failed" {
		did = "For " + entry.Title + "."
	}
	if waiting > 0 {
		did += fmt.Sprintf(" %d more to do.", waiting)
	}
	return sourceRun{State: imp.State, Updated: imp.Updated, Error: imp.Error, Did: did}, nil
}

func quantity(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
