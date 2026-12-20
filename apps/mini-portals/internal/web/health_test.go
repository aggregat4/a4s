package web

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
)

func TestHealthCountsTheCatalogAndFlagsEntriesWithoutLinks(t *testing.T) {
	p := newDevPortal(t)
	church := p.createEntry("Church of the Light", 1989)
	house := p.createEntry("Row House in Sumiyoshi", 1976)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/entries/"+itoa(church)+"/links",
		url.Values{"url": {"https://example.org/church"}, "title": {"An essay"}}).status)
	_, err := p.store.CreateProposal(context.Background(), store.ProposalInput{
		EntryID: church, URL: "https://example.org/review", Title: "A review", MadeBy: "curator",
	})
	require.NoError(t, err)

	page := p.get("/curate/health")
	require.Equal(t, http.StatusOK, page.status)
	assert.Contains(t, page.body, `<li><a href="/curate/health">Health</a></li>`)
	assert.Contains(t, page.body, `<dt>Entries</dt><dd>2</dd>`)
	assert.Contains(t, page.body, `<dt>Links</dt><dd>1</dd>`)
	assert.Contains(t, page.body, `<dt>Published images</dt><dd>0</dd>`)
	assert.Contains(t, page.body, `<dt>Waiting for review</dt><dd>1</dd>`)

	// Only the house has no link yet.
	assert.Contains(t, page.body, "Entries without links (1)")
	assert.Contains(t, page.body, `<a href="/curate/entries/`+itoa(house)+`">Row House in Sumiyoshi</a>`)
	assert.NotContains(t, page.body, `<a href="/curate/entries/`+itoa(church)+`">`)

	require.Equal(t, http.StatusSeeOther, p.post("/curate/entries/"+itoa(house)+"/links",
		url.Values{"url": {"https://example.org/house"}, "title": {"A visit"}}).status)
	page = p.get("/curate/health")
	assert.Contains(t, page.body, `<dt>Links</dt><dd>2</dd>`)
	assert.Contains(t, page.body, "Every entry has a link.")
}
