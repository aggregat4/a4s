package web

import (
	"context"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTheEntriesListShowsWhichAreVerified(t *testing.T) {
	p := newDevPortal(t)
	id := p.createEntry("Church of the Light", 1989)
	row := func() string {
		_, after, _ := strings.Cut(p.get("/curate/entries").body, ">Church of the Light</a>")
		before, _, _ := strings.Cut(after, "</tr>")
		return before
	}
	for _, verified := range []bool{true, false} {
		require.NoError(t, p.store.VerifyEntry(context.Background(), id, verified))
		assert.Equal(t, verified, strings.Contains(row(), ">Verified<"))
		assert.Equal(t, !verified, strings.Contains(row(), ">Unverified<"))
	}
}

func TestTheEntriesListShowsTheStateOfPostDrafts(t *testing.T) {
	site := foundSite(t)
	p, worker := searching(t, `"budget": {"currency": "USD", "monthly": 1},
		"search": {"provider": "brave", "price_per_query": 0.005}`, &clock{now: testNow})
	church := p.createEntry("Church of the Light", 1989)
	house := p.createEntry("Row House in Sumiyoshi", 1976)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/entries/"+itoa(church)+"/links", url.Values{"url": {site + "/church"}, "title": {"Chapel"}}).status)
	state := func(id int64, text string) string {
		return `<a href="/curate/entries/` + itoa(id) + `#post-draft">` + text + `</a>`
	}
	list := func() string { return p.get("/curate/entries").body }
	assert.NotContains(t, list(), "#post-draft")

	require.Equal(t, http.StatusSeeOther, p.post("/curate/post-drafts", url.Values{
		"entry": {itoa(church), itoa(house)}, "confirm": {"yes"}}).status)
	assert.Contains(t, list(), state(church, "Waiting to draft"))
	assert.Contains(t, list(), state(house, "Waiting to draft"))

	// The house has no links to draft from.
	draftPostOnce(t, worker)
	draftPostOnce(t, worker)
	page := list()
	assert.Contains(t, page, state(church, "Ready to review"))
	assert.Contains(t, page, state(house, "Drafting failed"))
	failed, ok, err := p.store.OpenPostDraft(context.Background(), house)
	require.NoError(t, err)
	require.True(t, ok)
	require.NotEmpty(t, failed.Error)
	assert.Contains(t, page, template.HTMLEscapeString(failed.Error))

	// Drafting again takes the place of the failure.
	_, err = p.store.QueuePostDraft(context.Background(), house, "")
	require.NoError(t, err)
	_, ok, err = p.store.ClaimPostDraft(context.Background())
	require.NoError(t, err)
	require.True(t, ok)
	page = list()
	assert.Contains(t, page, state(house, "Drafting now"))
	assert.NotContains(t, page, "Drafting failed")

	// A reviewed draft has nothing left to show.
	d, _, err := p.store.OpenPostDraft(context.Background(), church)
	require.NoError(t, err)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/post-drafts/"+itoa(d.ID)+"/approve", nil).status)
	assert.NotContains(t, list(), "/curate/entries/"+itoa(church)+"#post-draft")
}
