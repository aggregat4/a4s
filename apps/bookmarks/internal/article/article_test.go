package article

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const content = `<div><p>One &amp; two 😋</p><p>three</p>` +
	`<img src="https://a.example/1.png" alt="A cat"/><img src="https://a.example/1.png"/><a href="/x"><img src="https://a.example/2.png" alt="A &#34;dog&#34;"/></a><img src="data:x"/></div>`

func TestExamine(t *testing.T) {
	contents, err := Examine(content)
	require.NoError(t, err)
	assert.Equal(t, len("One & two ")+2+len("three"), contents.Length, "as a browser counts, where the emoji has length 2")
	assert.Equal(t, 5, contents.Words)
	assert.Equal(t, []string{"https://a.example/1.png", "https://a.example/2.png"}, contents.Images)
}

func TestWithStoredImages(t *testing.T) {
	result, err := WithStoredImages(content, map[string]Image{"https://a.example/1.png": {Path: "/images/1", Width: 30, Height: 20}})
	require.NoError(t, err)
	assert.Contains(t, result, `<img src="/images/1" alt="A cat" width="30" height="20" loading="lazy"/>`)
	assert.Contains(t, result, `<span class="missing-image" role="img" aria-label="Image not available: A &#34;dog&#34;"></span>`)
	assert.NotContains(t, result, "a.example", "nothing is loaded from the original site")

	before, err := Examine(content)
	require.NoError(t, err)
	after, err := Examine(result)
	require.NoError(t, err)
	assert.Equal(t, before.Length, after.Length)
}
