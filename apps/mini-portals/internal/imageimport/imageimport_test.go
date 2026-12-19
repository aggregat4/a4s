package imageimport

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCommonsFilesAreFoundInTheirAddresses(t *testing.T) {
	for address, name := range map[string]string{
		"https://commons.wikimedia.org/wiki/File:Church_of_Light.JPG":                                                                 "Church_of_Light.JPG",
		"https://commons.wikimedia.org/wiki/File:Church%20of%20Light.JPG":                                                             "Church_of_Light.JPG",
		"http://commons.wikimedia.org/wiki/Special:FilePath/Church%20of%20Light.JPG":                                                  "Church_of_Light.JPG",
		"https://upload.wikimedia.org/wikipedia/commons/c/c6/Church_of_Light.JPG":                                                     "Church_of_Light.JPG",
		"https://upload.wikimedia.org/wikipedia/commons/thumb/c/c6/Church_of_Light.JPG/250px-Church_of_Light.JPG":                     "Church_of_Light.JPG",
		"https://thumb.wikimedia.org/wikipedia/commons/thumb/9/90/Church_on_the_Water.jpg/500px-Church_on_the_Water.jpg?utm_source=x": "Church_on_the_Water.jpg",
		"https://upload.wikimedia.org/wikipedia/commons/thumb/a/ab/%E6%B0%B4%E5%BE%A1%E5%A0%82.jpg/320px-x.jpg":                       "水御堂.jpg",
	} {
		got, ok := commonsFile(address)
		assert.True(t, ok, address)
		assert.Equal(t, name, got, address)
	}
	for _, address := range []string{
		"https://upload.wikimedia.org/wikipedia/en/4/4a/Poster.jpg", // a file of English Wikipedia, often not free
		"https://commons.wikimedia.org/wiki/Category:Tadao_Ando",
		"https://example.org/wiki/File:Church_of_Light.JPG",
	} {
		_, ok := commonsFile(address)
		assert.False(t, ok, address)
	}
}

func TestCommonsHTMLBecomesText(t *testing.T) {
	assert.Equal(t, "The original uploader was Bujatt at English Wikipedia.",
		plainText(`The original uploader was <a href="https://en.wikipedia.org/wiki/User:Bujatt">Bujatt</a> at <a href="x">English Wikipedia</a>.`))
	assert.Equal(t, "Photo: Ōno & Sons (2004)", plainText(`Photo: <bdi>Ōno &amp; Sons</bdi> (<span>2004</span>)`))
}
