package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTheExamplePortalsLoad(t *testing.T) {
	for _, name := range []string{"portal.json", "portal-dev.json"} {
		path := filepath.Join("..", "..", "..", "..", "deploy", "config", "mini-portals-ando", name)
		p, err := Load(path)
		require.NoError(t, err, name)
		assert.Equal(t, "Tadao Ando", p.Title)
		assert.Equal(t, filepath.Join("..", "..", "..", "..", "deploy", "config", "mini-portals-ando", "theme"), p.Theme)
		_, err = os.Stat(filepath.Join(p.Theme, "theme.css"))
		require.NoError(t, err)
	}
}

func TestCommentsAreAllowed(t *testing.T) {
	p, err := Parse([]byte("{\n// What the pages show.\n\"title\": \"Ando\", /* no budget */\n}"))
	require.NoError(t, err)
	assert.Equal(t, "Ando", p.Title)
}

func TestDefaults(t *testing.T) {
	p, err := Parse([]byte(`{"title": "Ando", "budget": {"monthly": 2},
		"model": {"base_url": "https://api.eu.mistral.ai/v1", "name": "m", "input_price": 0.1, "output_price": 0.4}}`))
	require.NoError(t, err)
	assert.Equal(t, "USD", p.Budget.Currency)
	assert.Equal(t, 800, p.Model.MaxOutputTokens)
	assert.Equal(t, 3, p.Model.Attempts)
	assert.Equal(t, 40000, p.Model.ResearchChars)
	assert.Equal(t, 2500, p.Model.ResearchOutputTokens)
	assert.Equal(t, 1.0, p.Budget.Curation, "half the monthly budget")
	assert.Equal(t, 15, p.Fetch.TimeoutSeconds)
	assert.Empty(t, p.Fetch.UserAgent, "the server sets it from the portal's address")
	assert.Equal(t, 6, p.Images.PerSource)
	assert.Equal(t, int64(20<<20), p.Images.MaxBytes)
	assert.Equal(t, "https://commons.wikimedia.org/w/api.php", p.Images.CommonsAPI)
	assert.Equal(t, "MiniPortals/1 (+https://ando.example.org; https://github.com/aggregat4/a4s)",
		DefaultUserAgent("https://ando.example.org"))
}

func TestSearchDefaults(t *testing.T) {
	p, err := Parse([]byte(`{"title": "Ando", "budget": {"monthly": 2},
		"search": {"provider": "brave", "price_per_query": 0.005},
		"monitoring": {"queries": [{"query": "Tadao Ando"}]}, "finding": {}}`))
	require.NoError(t, err)
	assert.Equal(t, 1.0, p.Budget.Monitoring, "half the monthly budget")
	assert.Equal(t, 10, p.Search.Results)
	assert.Equal(t, "https://api.search.brave.com/res/v1/web/search", p.Search.Endpoint)
	assert.Equal(t, 24, p.Monitoring.EveryHours)
	assert.Equal(t, 20, p.Monitoring.MaxNew)
	assert.Equal(t, 3, p.Finding.Names)
	assert.Equal(t, 10, p.Finding.MaxNew)

	assert.False(t, p.Search.Skips("www.youtube.com"), "no site is skipped unless listed")

	p, err = Parse([]byte(`{"title": "Ando", "budget": {"monthly": 2},
		"search": {"provider": "brave", "price_per_query": 0.005, "skip_sites": [" YouTube.com ", "youtu.be"]}}`))
	require.NoError(t, err)
	assert.Equal(t, []string{"youtube.com", "youtu.be"}, p.Search.SkipSites)
	for host, skipped := range map[string]bool{
		"youtube.com": true, "www.youtube.com": true, "M.YouTube.com.": true, "youtu.be": true,
		"notyoutube.com": false, "youtube.com.example.org": false, "example.org": false,
	} {
		assert.Equal(t, skipped, p.Search.Skips(host), host)
	}

	// Feeds need no search.
	p, err = Parse([]byte(`{"title": "Ando", "monitoring": {"feeds": [{"url": "https://example.org/feed.xml"}]}}`))
	require.NoError(t, err)
	assert.Nil(t, p.Search)
}

func TestLinksAreCheckedMonthlyUnlessSet(t *testing.T) {
	p, err := Parse([]byte(`{"title": "Ando"}`))
	require.NoError(t, err)
	assert.Equal(t, Links{EveryDays: 30, PerRun: 20, Archive: "https://archive.org/wayback/available"}, p.Links)
}

func TestMistakesAreRefused(t *testing.T) {
	for name, file := range map[string]string{
		"no title":                   `{}`,
		"unknown setting":            `{"title": "Ando", "colour": "grey"}`,
		"no prices":                  `{"title": "Ando", "budget": {"monthly": 1}, "model": {"base_url": "https://x", "name": "m"}}`,
		"no budget":                  `{"title": "Ando", "model": {"base_url": "https://x", "name": "m", "input_price": 1, "output_price": 1}}`,
		"negative budget":            `{"title": "Ando", "budget": {"monthly": -1}}`,
		"unknown search":             `{"title": "Ando", "budget": {"monthly": 1}, "search": {"provider": "google", "price_per_query": 0.005}}`,
		"unpriced search":            `{"title": "Ando", "budget": {"monthly": 1}, "search": {"provider": "brave"}}`,
		"skipped address":            `{"title": "Ando", "budget": {"monthly": 1}, "search": {"provider": "brave", "price_per_query": 0.005, "skip_sites": ["https://youtube.com/"]}}`,
		"too many results":           `{"title": "Ando", "budget": {"monthly": 1}, "search": {"provider": "brave", "price_per_query": 0.005, "results": 50}}`,
		"queries unsearched":         `{"title": "Ando", "monitoring": {"queries": [{"query": "Tadao Ando"}]}}`,
		"nothing to monitor":         `{"title": "Ando", "monitoring": {}}`,
		"feed not on the web":        `{"title": "Ando", "monitoring": {"feeds": [{"url": "file:///etc/passwd"}]}}`,
		"unknown freshness":          `{"title": "Ando", "monitoring": {"freshness": "pq", "feeds": [{"url": "https://example.org/f"}]}}`,
		"finding unsearched":         `{"title": "Ando", "finding": {}}`,
		"monitoring over the budget": `{"title": "Ando", "budget": {"monthly": 1, "monitoring": 2}}`,
		"curation over the budget":   `{"title": "Ando", "budget": {"monthly": 1, "curation": 2}}`,
		"negative research limit": `{"title": "Ando", "budget": {"monthly": 1},
			"model": {"base_url": "https://m.example", "name": "m", "input_price": 1, "output_price": 1, "research_chars": -1}}`,
		"links checked never": `{"title": "Ando", "links": {"every_days": -1}}`,
		"too many retries":    `{"title": "Ando", "budget": {"monthly": 1}, "model": {"base_url": "https://x", "name": "m", "input_price": 1, "output_price": 1, "attempts": 9}}`,
	} {
		_, err := Parse([]byte(file))
		assert.Error(t, err, name)
	}
}

func TestMapNeedsATileAddress(t *testing.T) {
	parse := func(tiles string) (Portal, error) {
		return Parse([]byte(`{"title": "Tadao Ando", "map": {"tiles": "` + tiles + `"}}`))
	}
	portal, err := parse("https://tiles.example/{z}/{x}/{y}.mvt")
	require.NoError(t, err)
	assert.Equal(t, 14, portal.Map.MaxZoom)
	assert.Equal(t, "https://tile.openstreetmap.org/{z}/{x}/{y}.png", portal.Map.CuratorTiles)
	assert.Empty(t, portal.Map.Places, "a portal chooses to use the search")
	_, err = parse(`https://tiles.example/{z}/{x}/{y}.mvt", "places": "nominatim`)
	require.Error(t, err)
	origin, err := TileOrigin(portal.Map.Tiles)
	require.NoError(t, err)
	assert.Equal(t, "https://tiles.example", origin)

	// The origin goes into a security policy, so it must be one and only
	// that.
	for _, tiles := range []string{"", "/{z}/{x}/{y}.mvt", "https://tiles.example/{z}/{x}.mvt", "https://a;script-src/{z}/{x}/{y}", "https://{z}.example/{x}/{y}"} {
		_, err := parse(tiles)
		assert.Error(t, err, tiles)
		if tiles != "" {
			_, err = parse(`https://tiles.example/{z}/{x}/{y}.mvt", "curator_tiles": "` + tiles)
			assert.Error(t, err, "review "+tiles)
		}
	}
}

func TestOpenverseSettings(t *testing.T) {
	p, err := Parse([]byte(`{"title": "Ando", "images": {"openverse": {}}}`))
	require.NoError(t, err)
	assert.Equal(t, &Openverse{
		Licences: []string{"by", "by-sa", "cc0", "pdm"}, Names: 3, PerEntry: 4, PerCreator: 2,
		Endpoint: "https://api.openverse.org/v1",
	}, p.Images.Openverse)

	_, err = Parse([]byte(`{"title": "Ando", "images": {"openverse": {"licences": ["by-nd"]}}}`))
	assert.ErrorContains(t, err, "allows no changes")
	_, err = Parse([]byte(`{"title": "Ando", "images": {"openverse": {"licences": ["free"]}}}`))
	assert.ErrorContains(t, err, "not a licence")
}
