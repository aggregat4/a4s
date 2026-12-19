// Package config reads a portal's configuration file: what the portal is
// about, how it looks, and which model drafts its proposals within which
// budget. Deployment settings (port, database, sign-in, secrets) come from
// the environment instead.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
)

// Portal is a portal's configuration file.
type Portal struct {
	// Title and Description describe the portal on its pages and its feed.
	Title       string `json:"title"`
	Description string `json:"description"`
	// Scope tells the model what belongs in the portal, in a sentence or
	// two, such as "The work of the architect Tadao Ando (安藤忠雄)".
	Scope string `json:"scope"`
	// Theme is a folder with the portal's theme.css, relative to the
	// configuration file. Empty means the plain built-in theme.
	Theme string `json:"theme"`
	// Model drafts proposals. Without it, a submitted URL becomes a
	// proposal with the page's title and nothing more.
	Model *Model `json:"model"`
	// Budget bounds what paid work may cost.
	Budget Budget `json:"budget"`
	// Fetch bounds how pages are read.
	Fetch Fetch `json:"fetch"`
	// Seed says where the catalog comes from. Without it, entries are
	// added by hand and from drafts.
	Seed *Seed `json:"seed"`
	// Images bounds downloading and keeping images.
	Images Images `json:"images"`
}

// Images bounds the images taken from one address, and each image.
type Images struct {
	// PerSource is the most images proposed from one address.
	PerSource int `json:"per_source"`
	// MaxBytesPerSource bounds the bytes downloaded for one address.
	MaxBytesPerSource int64 `json:"max_bytes_per_source"`
	// MaxBytes bounds one image file, downloaded or uploaded.
	MaxBytes int64 `json:"max_bytes"`
	// MaxSide is the longest side kept; SmallSide that of the copy shown
	// in galleries.
	MaxSide   int `json:"max_side"`
	SmallSide int `json:"small_side"`
	// MinSide leaves out pictures smaller than this, such as icons.
	MinSide int `json:"min_side"`
	// CommonsAPI is Wikimedia Commons' API, asked for a file's licence and
	// author.
	CommonsAPI string `json:"commons_api"`
}

// Seed is where a portal's catalog is proposed from.
type Seed struct {
	Wikidata Wikidata `json:"wikidata"`
}

// Wikidata selects a portal's works: every item whose Property names Item,
// such as architect (P84) Tadao Ando (Q208220). Names are taken in
// Languages, the first of which gives the titles.
type Wikidata struct {
	Property  string   `json:"property"`
	Item      string   `json:"item"`
	Languages []string `json:"languages"`
	// Endpoint is the SPARQL endpoint, by default Wikidata's.
	Endpoint string `json:"endpoint"`
}

// Model is an OpenAI-compatible chat completions API and what it charges.
// The API key comes from the environment.
type Model struct {
	// BaseURL is the API's address up to /chat/completions, such as
	// https://api.eu.mistral.ai/v1.
	BaseURL string `json:"base_url"`
	// Name is the model's ID, such as deepseek-v4-1-flash-1017.
	Name string `json:"name"`
	// Prices per million tokens, in the budget's currency.
	InputPrice  float64 `json:"input_price"`
	OutputPrice float64 `json:"output_price"`
	// MaxOutputTokens bounds each answer, and so its cost.
	MaxOutputTokens int `json:"max_output_tokens"`
	// MaxSourceChars bounds how much of a page is sent.
	MaxSourceChars int `json:"max_source_chars"`
	// TimeoutSeconds bounds each request; Attempts is how often a request
	// is tried in all when the API is busy or fails.
	TimeoutSeconds int `json:"timeout_seconds"`
	Attempts       int `json:"attempts"`
}

// Budget is the monthly spending limit, in Currency.
type Budget struct {
	Currency string  `json:"currency"`
	Monthly  float64 `json:"monthly"`
}

// Fetch bounds reading pages.
type Fetch struct {
	// UserAgent names the portal to the sites it reads. Empty means
	// MiniPortals with the portal's address and the project's, which
	// Wikimedia asks of the tools that use its sites.
	UserAgent      string `json:"user_agent"`
	MaxBytes       int64  `json:"max_bytes"`
	TimeoutSeconds int    `json:"timeout_seconds"`
	// HostIntervalSeconds is the least time between two requests to one
	// host.
	HostIntervalSeconds int `json:"host_interval_seconds"`
}

// Load reads and checks the configuration file at path, and fills in the
// defaults. A relative theme folder is made relative to the file.
func Load(path string) (Portal, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Portal{}, err
	}
	p, err := Parse(data)
	if err != nil {
		return Portal{}, fmt.Errorf("%s: %w", path, err)
	}
	if p.Theme != "" && !filepath.IsAbs(p.Theme) {
		p.Theme = filepath.Join(filepath.Dir(path), p.Theme)
	}
	return p, nil
}

// Parse reads and checks a configuration and fills in the defaults.
func Parse(data []byte) (Portal, error) {
	var p Portal
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&p); err != nil {
		return Portal{}, err
	}
	p.Title = strings.TrimSpace(p.Title)
	if p.Title == "" {
		return Portal{}, errors.New("title is required")
	}
	if p.Budget.Currency == "" {
		p.Budget.Currency = "USD"
	}
	if p.Budget.Monthly < 0 || math.IsNaN(p.Budget.Monthly) {
		return Portal{}, errors.New("budget.monthly must not be negative")
	}
	if p.Fetch.MaxBytes == 0 {
		p.Fetch.MaxBytes = 2 << 20
	}
	if p.Fetch.TimeoutSeconds == 0 {
		p.Fetch.TimeoutSeconds = 15
	}
	if p.Fetch.HostIntervalSeconds == 0 {
		p.Fetch.HostIntervalSeconds = 2
	}
	images := &p.Images
	for _, d := range []struct {
		value *int
		def   int
	}{{&images.PerSource, 6}, {&images.MaxSide, 2000}, {&images.SmallSide, 640}, {&images.MinSide, 300}} {
		if *d.value == 0 {
			*d.value = d.def
		}
		if *d.value < 0 {
			return Portal{}, errors.New("images settings must not be negative")
		}
	}
	if images.MaxBytes == 0 {
		images.MaxBytes = 20 << 20
	}
	if images.MaxBytesPerSource == 0 {
		images.MaxBytesPerSource = 60 << 20
	}
	if images.MaxBytes < 0 || images.MaxBytesPerSource < 0 {
		return Portal{}, errors.New("images settings must not be negative")
	}
	if images.CommonsAPI == "" {
		images.CommonsAPI = "https://commons.wikimedia.org/w/api.php"
	}
	if p.Seed != nil {
		w := &p.Seed.Wikidata
		if w.Property == "" || w.Item == "" {
			return Portal{}, errors.New("seed.wikidata needs property and item")
		}
		if len(w.Languages) == 0 {
			w.Languages = []string{"en"}
		}
		if w.Endpoint == "" {
			w.Endpoint = "https://query.wikidata.org/sparql"
		}
	}
	if m := p.Model; m != nil {
		if m.BaseURL == "" || m.Name == "" {
			return Portal{}, errors.New("model needs base_url and name")
		}
		if m.InputPrice <= 0 || m.OutputPrice <= 0 {
			return Portal{}, errors.New("model needs input_price and output_price, so that its cost is known")
		}
		if p.Budget.Monthly == 0 {
			return Portal{}, errors.New("a model needs a budget.monthly above zero")
		}
		if m.MaxOutputTokens == 0 {
			m.MaxOutputTokens = 800
		}
		if m.MaxSourceChars == 0 {
			m.MaxSourceChars = 12000
		}
		if m.TimeoutSeconds == 0 {
			m.TimeoutSeconds = 60
		}
		if m.Attempts == 0 {
			m.Attempts = 3
		}
		if m.Attempts < 1 || m.Attempts > 5 {
			return Portal{}, errors.New("model.attempts must be between 1 and 5")
		}
	}
	return p, nil
}

// DefaultUserAgent is the user agent of a portal at baseURL whose file
// sets none.
func DefaultUserAgent(baseURL string) string {
	return "MiniPortals/1 (+" + baseURL + "; https://github.com/aggregat4/a4s)"
}
