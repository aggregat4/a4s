package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLookup(t *testing.T) {
	parse := func(lookup string) (*Lookup, error) {
		p, err := Parse([]byte(`{"title": "Tadao Ando", "lookup": ` + lookup + `}`))
		return p.Lookup, err
	}
	for lookup, want := range map[string][2]string{
		`{"name": "Google", "url": "https://www.google.com/search?q={searchTerms}"}`: {
			"Google", "https://www.google.com/search?q=Caf%C3%A9%20%26%20%2B%20Tadao%20Ando"},
		`{"url": "https://www.example.org/find/{searchTerms}?page={startPage?}&l={language?}", "subject": "architect"}`: {
			"example.org", "https://www.example.org/find/Caf%C3%A9%20%26%20%2B%20architect?page=&l="},
	} {
		l, err := parse(lookup)
		require.NoError(t, err, lookup)
		assert.Equal(t, want, [2]string{l.Name, l.Address("Café & +")})
	}
	for _, url := range []string{
		"", "https://example.org/", "https://example.org/?q={searchTerms}&p={startPage}",
		"javascript:alert({searchTerms})", "//example.org/{searchTerms}", "https://{searchTerms}/", "https://{searchTerms}.example.org/",
	} {
		_, err := parse(`{"url": "` + url + `"}`)
		assert.ErrorContains(t, err, "lookup.url", url)
	}
	l, err := Parse([]byte(`{"title": "Tadao Ando"}`))
	require.NoError(t, err)
	assert.Nil(t, l.Lookup)
}
