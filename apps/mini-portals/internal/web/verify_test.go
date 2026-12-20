package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCuratorsWorkThroughUnverifiedEntries(t *testing.T) {
	p, worker := seeding(t)
	require.Equal(t, http.StatusSeeOther, p.post("/curate/seed", nil).status)
	seedOnce(t, worker)
	for _, title := range []string{"Church of the Light", "Akita Museum of Art"} {
		require.Equal(t, http.StatusSeeOther, p.post("/curate/entry-proposals/"+entryProposalID(t, p.store, title)+"/approve",
			url.Values{"title": {title}}).status)
	}
	// An entry a curator adds by hand is verified as it is added.
	require.Equal(t, http.StatusSeeOther, p.post("/curate/entries", url.Values{"title": {"Row House in Sumiyoshi"}, "year": {"1976"}}).status)
	entries, err := p.store.Entries(context.Background())
	require.NoError(t, err)
	ids := map[string]string{}
	for _, e := range entries {
		ids[e.Title] = itoa(e.ID)
	}

	health := p.get("/curate/health").body
	assert.Contains(t, health, `<dt>Verified</dt><dd>1 of 3</dd>`)
	assert.Contains(t, health, "Unverified entries (2)")
	unverified := health[strings.Index(health, "Unverified entries"):]
	assert.Less(t, strings.Index(unverified, "Church of the Light"), strings.Index(unverified, "Akita Museum of Art"), "oldest first")
	assert.Contains(t, p.get("/curate/entries/"+ids["Row House in Sumiyoshi"]).body, "Verified on 19 December 2026.")

	church := "/curate/entries/" + ids["Church of the Light"]
	page := p.get(church).body
	assert.Contains(t, page, "Unverified.")
	assert.Contains(t, page, `action="`+church+`/verify"`)
	require.Equal(t, http.StatusSeeOther, p.post(church+"/verify", nil).status)
	assert.Contains(t, p.get(church).body, "Verified on 19 December 2026.")

	// Editing its facts keeps it verified.
	require.Equal(t, http.StatusSeeOther, p.post(church, url.Values{"title": {"Church of the Light"}, "year": {"1989"}}).status)
	health = p.get("/curate/health").body
	assert.Contains(t, health, `<dt>Verified</dt><dd>2 of 3</dd>`)
	assert.Contains(t, health, "Unverified entries (1)")

	// A curator can take it back; verification is not public.
	require.Equal(t, http.StatusSeeOther, p.post(church+"/unverify", nil).status)
	assert.Contains(t, p.get(church).body, "Unverified.")
	assert.NotContains(t, p.follow("/works/"+ids["Church of the Light"]).body, "erified")
}
