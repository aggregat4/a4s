package monitor

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCleanMakesFoundAddressesComparable(t *testing.T) {
	for raw, want := range map[string]string{
		"https://Example.COM/a?utm_source=brave&id=3#top": "https://example.com/a?id=3",
		"https://example.com/a?fbclid=x":                  "https://example.com/a",
		"http://example.com/":                             "http://example.com/",
	} {
		got, ok := Clean(raw)
		assert.True(t, ok, raw)
		assert.Equal(t, want, got, raw)
	}
	for _, raw := range []string{"ftp://example.com/a", "/relative", "mailto:a@example.com"} {
		_, ok := Clean(raw)
		assert.False(t, ok, raw)
	}
}

func TestJapaneseNamesAreSearchedInJapanese(t *testing.T) {
	context := map[string]string{"en": "Tadao Ando", "ja": "安藤忠雄"}
	q := nameQuery("光の教会", context)
	assert.Equal(t, "光の教会 安藤忠雄", q.Text)
	assert.Equal(t, "ja", q.Language)
	assert.Equal(t, "JP", q.Country)
	q = nameQuery("Church of the Light", context)
	assert.Equal(t, "Church of the Light Tadao Ando", q.Text)
	assert.Empty(t, q.Language)
	assert.Equal(t, "Church of the Light", nameQuery("Church of the Light", nil).Text)
}
