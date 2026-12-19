package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTheExamplePortalsLoad(t *testing.T) {
	for _, name := range []string{"portal.json", "portal-mistral.example.json"} {
		path := filepath.Join("..", "..", "..", "..", "deploy", "config", "mini-portals-ando", name)
		p, err := Load(path)
		require.NoError(t, err, name)
		assert.Equal(t, "Tadao Ando", p.Title)
		assert.Equal(t, filepath.Join("..", "..", "..", "..", "deploy", "config", "mini-portals-ando", "theme"), p.Theme)
		_, err = os.Stat(filepath.Join(p.Theme, "theme.css"))
		require.NoError(t, err)
	}
}

func TestDefaults(t *testing.T) {
	p, err := Parse([]byte(`{"title": "Ando", "budget": {"monthly": 2},
		"model": {"base_url": "https://api.eu.mistral.ai/v1", "name": "m", "input_price": 0.1, "output_price": 0.4}}`))
	require.NoError(t, err)
	assert.Equal(t, "USD", p.Budget.Currency)
	assert.Equal(t, 800, p.Model.MaxOutputTokens)
	assert.Equal(t, 3, p.Model.Attempts)
	assert.Equal(t, 15, p.Fetch.TimeoutSeconds)
	assert.Contains(t, p.Fetch.UserAgent, "MiniPortals/")
}

func TestMistakesAreRefused(t *testing.T) {
	for name, file := range map[string]string{
		"no title":         `{}`,
		"unknown setting":  `{"title": "Ando", "colour": "grey"}`,
		"no prices":        `{"title": "Ando", "budget": {"monthly": 1}, "model": {"base_url": "https://x", "name": "m"}}`,
		"no budget":        `{"title": "Ando", "model": {"base_url": "https://x", "name": "m", "input_price": 1, "output_price": 1}}`,
		"negative budget":  `{"title": "Ando", "budget": {"monthly": -1}}`,
		"too many retries": `{"title": "Ando", "budget": {"monthly": 1}, "model": {"base_url": "https://x", "name": "m", "input_price": 1, "output_price": 1, "attempts": 9}}`,
	} {
		_, err := Parse([]byte(file))
		assert.Error(t, err, name)
	}
}
