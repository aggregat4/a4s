package web

import (
	"context"
	"net/http"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
)

// The pages on which an entry is chosen run the script that searches, where
// the client has it, and may read from no other site. Without it, they are a
// plain select.
func TestEntryPickersAreSearchable(t *testing.T) {
	add := func(p *testPortal) string {
		_, err := p.store.CreateEntry(context.Background(), store.EntryInput{Title: "Church of the Light", Slug: "church", Aliases: []string{"光の教会", `"Ibaraki"`}})
		require.NoError(t, err)
		return "/curate/entries/" + itoa(p.createEntry("Water Temple", 1991))
	}
	p := newPortal(t, openStore(t), Config{DevUser: "curator", Client: fstest.MapFS{"entry-picker.js": {Data: []byte("export {}")}}})
	edit := add(p)
	for _, path := range []string{"/curate", edit} {
		page := p.get(path)
		policy := page.header.Get("Content-Security-Policy")
		assert.Contains(t, policy, "default-src 'self'; object-src 'none'", path)
		assert.NotContains(t, policy, "script-src 'none'", path)
		assert.Contains(t, policy, "require-trusted-types-for 'script'; trusted-types 'none'", path)
		assert.Contains(t, page.body, `src="/client/entry-picker.js"`, path)
		assert.Contains(t, page.body, "data-names=\"光の教会\n&#34;Ibaraki&#34;\">Church of the Light</option>", path)
	}
	assert.Equal(t, http.StatusOK, p.get("/client/entry-picker.js").status)
	assert.Contains(t, p.get("/curate/entries").header.Get("Content-Security-Policy"), "script-src 'none'")

	p = newDevPortal(t)
	add(p)
	page := p.get("/curate")
	assert.Contains(t, page.header.Get("Content-Security-Policy"), "script-src 'none'")
	assert.NotContains(t, page.body, "data-names")
	assert.Contains(t, page.body, ">Church of the Light</option>")
}
