package web

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/config"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
)

// Where entries are reviewed, each links to a web search for it, if the
// portal names one.
func TestEntriesUnderReviewLinkToAWebSearch(t *testing.T) {
	const link = `<a href="https://search.example/?q=Water%20Temple%20Tadao%20Ando" target="_blank" aria-label="Search Example for Water Temple (new tab)">Search Example</a>`
	lookup := &config.Lookup{Name: "Example", URL: "https://search.example/?q={searchTerms}", Subject: "Tadao Ando"}
	for _, l := range []*config.Lookup{lookup, nil} {
		ctx := context.Background()
		p := newPortal(t, openStore(t), Config{DevUser: "curator", Lookup: l})
		_, err := p.store.ProposeEntries(ctx, []store.EntryProposalInput{{Title: "Water Temple", Wikidata: "Q1", MadeBy: "seed"}})
		require.NoError(t, err)
		newEntries := p.get("/curate/new-entries").body

		id, err := p.store.CreateEntry(ctx, store.EntryInput{Title: "Water Temple", Slug: "water-temple", Wikidata: "Q2"})
		require.NoError(t, err)
		unlocated := p.get("/curate/locations").body
		_, err = p.store.ProposeLocations(ctx, map[string][]store.Location{"Q2": {{Latitude: 34.5, Longitude: 134.9}}})
		require.NoError(t, err)

		for page, body := range map[string]string{
			"new entries": newEntries, "unlocated": unlocated,
			"locations": p.get("/curate/locations").body, "entry": p.get("/curate/entries/" + itoa(id)).body,
		} {
			assert.Contains(t, body, "Water Temple", page)
			if l != nil {
				assert.Contains(t, body, link, page)
			} else {
				assert.NotContains(t, body, `target="_blank"`, page)
			}
		}
	}
}
