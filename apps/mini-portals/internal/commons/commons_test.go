package commons

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCategoriesAreKnownByTheirAddress(t *testing.T) {
	for _, name := range []string{"Buildings by Andō Tadao", "Hhstyle.com/casa", "Who? (museum), 100%"} {
		found, ok := CategoryName(CategoryURL(name))
		assert.True(t, ok)
		assert.Equal(t, name, found)
	}
	for _, address := range []string{
		"https://commons.wikimedia.org/wiki/File:Church_of_Light.JPG",
		"https://commons.wikimedia.org/wiki/Category:",
		"https://example.org/wiki/Category:Churches",
	} {
		_, ok := CategoryName(address)
		assert.False(t, ok, address)
	}
}
