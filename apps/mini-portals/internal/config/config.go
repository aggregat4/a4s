// Package config reads a portal's configuration file: what the portal is
// about, how it looks, and which model drafts its proposals within which
// budget. It is JSON that may have comments and trailing commas. Deployment
// settings (port, database, sign-in, secrets) come from
// the environment instead.
package config

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/aggregat4/a4s/pkg/jsonc"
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
	// Search finds pages for monitoring and "Find sources"; without it
	// neither searches. Monitoring without search can still read feeds.
	Search     *Search     `json:"search"`
	Monitoring *Monitoring `json:"monitoring"`
	Finding    *Finding    `json:"finding"`
	// Lookup is the web search that curators are linked to; without it
	// there are no such links.
	Lookup *Lookup `json:"lookup"`
	// Links says how published links are checked.
	Links Links `json:"links"`
	// Map is the background of the maps; without it the public pages have
	// no maps, and run no scripts.
	Map *Map `json:"map"`
}

// Map says where the background of the maps comes from. Readers' browsers
// ask the tile server directly.
type Map struct {
	// Tiles is the address of vector tiles in the Shortbread schema, with
	// {z}, {x} and {y} in it, such as
	// https://vector.openstreetmap.org/shortbread_v1/{z}/{x}/{y}.mvt.
	Tiles string `json:"tiles"`
	// MaxZoom is the deepest zoom that has tiles; 14 unless set.
	MaxZoom int `json:"max_zoom"`
	// CuratorTiles is the address of the map that curators check and place
	// locations on: images, up to zoom 19, that name as much as possible.
	// OpenStreetMap's standard map unless set.
	CuratorTiles string `json:"curator_tiles"`
	// Places is the address of the Nominatim search that finds places for
	// curators by name, such as https://nominatim.openstreetmap.org/search.
	// Without it there is no such search: whoever names OpenStreetMap's own
	// has to follow its usage policy,
	// https://operations.osmfoundation.org/policies/nominatim/.
	Places string `json:"places"`
}

// TileOrigin is the origin of a tile address, such as
// https://vector.openstreetmap.org.
func TileOrigin(tiles string) (string, error) {
	u, err := url.Parse(tiles)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || strings.ContainsAny(u.Host, "{}; ,'\"") {
		return "", fmt.Errorf("map tiles %q are not at a web address", tiles)
	}
	return u.Scheme + "://" + u.Host, nil
}

// Links says how often published links are checked, and where an archived
// copy of a dead one is looked for. Checking costs nothing.
type Links struct {
	// EveryDays is how often each link is checked; 30 unless set. A link
	// that failed is checked again a day later, and is dead when it fails
	// twice in a row.
	EveryDays int `json:"every_days"`
	// PerRun bounds the links checked at a time; 20 unless set.
	PerRun int `json:"per_run"`
	// Archive is the Wayback Machine's availability API.
	Archive string `json:"archive"`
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
	// Openverse searches for openly licensed pictures of entries; without
	// it there is no such search.
	Openverse *Openverse `json:"openverse"`
}

// Openverse says which pictures are taken from Openverse, a search for
// openly licensed pictures on Flickr, Wikimedia Commons and other sites. Its
// client ID and secret come from the environment.
type Openverse struct {
	// Licences are the licences taken, by Openverse's names: "by", "by-sa",
	// "cc0" and "pdm" unless set. "by-nc" and "by-nc-sa" are for portals
	// that are not commercial.
	Licences []string `json:"licences"`
	// Subject is what the portal is about, in the words pictures are
	// titled or tagged with, such as "Tadao Ando". Pictures that have one
	// of them come first.
	Subject []string `json:"subject"`
	// Names is how many of an entry's names are searched for.
	Names int `json:"names"`
	// PerEntry is the most pictures proposed for an entry at a time, and
	// PerCreator the most of them by one photographer.
	PerEntry   int `json:"per_entry"`
	PerCreator int `json:"per_creator"`
	// Endpoint is the API's address.
	Endpoint string `json:"endpoint"`
}

// Seed is where a portal's catalog is proposed from.
type Seed struct {
	Wikidata Wikidata `json:"wikidata"`
	// Commons adds the works that have a category on Wikimedia Commons;
	// without it only Wikidata is asked.
	Commons *Commons `json:"commons"`
}

// Commons selects a category on Wikimedia Commons whose subcategories are
// one work each, such as "Buildings by Andō Tadao". It is read with the
// API in images.commons_api.
type Commons struct {
	Category string `json:"category"`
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
	// ReadsImages tells that the model takes images too. It then drafts
	// descriptions of the images that wait for review.
	ReadsImages bool `json:"reads_images"`
	// Prices per million tokens, in the budget's currency.
	InputPrice  float64 `json:"input_price"`
	OutputPrice float64 `json:"output_price"`
	// MaxOutputTokens bounds each answer, and so its cost.
	MaxOutputTokens int `json:"max_output_tokens"`
	// MaxSourceChars bounds how much of a page is sent.
	MaxSourceChars int `json:"max_source_chars"`
	// Research and posts read several pages and write more: ResearchChars
	// bounds all the text sent, and ResearchOutputTokens each answer.
	ResearchChars        int `json:"research_chars"`
	ResearchOutputTokens int `json:"research_output_tokens"`
	// TimeoutSeconds bounds each request; Attempts is how often a request
	// is tried in all when the API is busy or fails.
	TimeoutSeconds int `json:"timeout_seconds"`
	Attempts       int `json:"attempts"`
}

// Budget is the monthly spending limit, in Currency. Monitoring bounds,
// within it, what the portal spends on its own: searching, and drafting
// what it found. Curation bounds what curators spend on researching
// entries and drafting their posts. Each is half the monthly budget
// unless set.
type Budget struct {
	Currency   string  `json:"currency"`
	Monthly    float64 `json:"monthly"`
	Monitoring float64 `json:"monitoring"`
	Curation   float64 `json:"curation"`
}

// Search is the search provider the portal finds pages with.
type Search struct {
	// Provider is "brave", the only one so far.
	Provider string `json:"provider"`
	// PricePerQuery is what one query costs, in the budget's currency.
	PricePerQuery float64 `json:"price_per_query"`
	// Results is how many results of each query are read, at most 20.
	Results int `json:"results"`
	// Endpoint is the provider's address; tests point it elsewhere.
	Endpoint string `json:"endpoint"`
	// SkipSites are sites whose results are left out, such as video sites,
	// whose pages have no text to read. A site such as youtube.com covers
	// its subdomains too.
	SkipSites []string `json:"skip_sites"`
}

// Skips tells whether a result on host is left out.
func (s *Search) Skips(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	for _, site := range s.SkipSites {
		if host == site || strings.HasSuffix(host, "."+site) {
			return true
		}
	}
	return false
}

// Query is a search the portal runs, in a language and a country.
type Query struct {
	Query    string `json:"query"`
	Language string `json:"language"`
	Country  string `json:"country"`
}

// Feed is a trusted feed. When Match is set, only items that name one of
// its terms are taken, so that a general architecture feed can be read.
type Feed struct {
	URL   string   `json:"url"`
	Match []string `json:"match"`
}

// Monitoring is what the portal looks at on a schedule.
type Monitoring struct {
	// EveryHours is how often it looks; 24 unless set.
	EveryHours int `json:"every_hours"`
	// Freshness limits search results to recent ones: "pd" (a day), "pw"
	// (a week), "pm" (a month) or "py" (a year). Empty means any age.
	Freshness string  `json:"freshness"`
	Queries   []Query `json:"queries"`
	Feeds     []Feed  `json:"feeds"`
	// MaxNew is the most pages one run queues for drafting; 20 unless
	// set. What is left is found again by the next run.
	MaxNew int `json:"max_new"`
}

// Finding is how "Find sources" searches for one entry: by its title and
// other names, each with the context of its language, such as "Tadao
// Ando" for English names and "安藤忠雄" for Japanese ones.
type Finding struct {
	// Context maps a language ("en", "ja") to the words added to a name
	// in it; "" is for names of any other language.
	Context map[string]string `json:"context"`
	// Names is how many of the entry's names are searched for; 3 unless
	// set.
	Names int `json:"names"`
	// MaxNew is the most pages one search queues for drafting; 10 unless
	// set.
	MaxNew int `json:"max_new"`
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
	if err := jsonc.UnmarshalStrict(data, &p); err != nil {
		return Portal{}, err
	}
	p.Title = strings.TrimSpace(p.Title)
	if p.Title == "" {
		return Portal{}, errors.New("title is required")
	}
	if p.Lookup != nil {
		if err := p.Lookup.complete(p.Title); err != nil {
			return Portal{}, err
		}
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
	if images.Openverse != nil {
		if err := images.Openverse.check(); err != nil {
			return Portal{}, err
		}
	}
	if err := p.checkSearch(); err != nil {
		return Portal{}, err
	}
	links := &p.Links
	if links.EveryDays == 0 {
		links.EveryDays = 30
	}
	if links.PerRun == 0 {
		links.PerRun = 20
	}
	if links.EveryDays < 0 || links.PerRun < 0 {
		return Portal{}, errors.New("links settings must not be negative")
	}
	if links.Archive == "" {
		links.Archive = "https://archive.org/wayback/available"
	}
	if m := p.Map; m != nil {
		if m.CuratorTiles == "" {
			m.CuratorTiles = "https://tile.openstreetmap.org/{z}/{x}/{y}.png"
		}
		if u, err := url.Parse(m.Places); m.Places != "" && (err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.RawQuery != "") {
			return Portal{}, fmt.Errorf("map.places %q is not a web address", m.Places)
		}
		for _, tiles := range []string{m.Tiles, m.CuratorTiles} {
			if _, err := TileOrigin(tiles); err != nil {
				return Portal{}, err
			}
			for _, part := range []string{"{z}", "{x}", "{y}"} {
				if !strings.Contains(tiles, part) {
					return Portal{}, fmt.Errorf("map tiles %q need %s in their address", tiles, part)
				}
			}
		}
		if m.MaxZoom == 0 {
			m.MaxZoom = 14
		}
		if m.MaxZoom < 0 {
			return Portal{}, errors.New("map.max_zoom must not be negative")
		}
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
		if c := p.Seed.Commons; c != nil {
			c.Category = strings.TrimSpace(strings.TrimPrefix(c.Category, "Category:"))
			if c.Category == "" {
				return Portal{}, errors.New("seed.commons needs a category")
			}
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
		if m.ResearchChars == 0 {
			m.ResearchChars = 40000
		}
		if m.ResearchOutputTokens == 0 {
			m.ResearchOutputTokens = 2500
		}
		if m.MaxOutputTokens < 0 || m.MaxSourceChars < 0 || m.ResearchChars < 0 || m.ResearchOutputTokens < 0 {
			return Portal{}, errors.New("model limits must not be negative")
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

// check checks the Openverse settings and fills in their defaults.
func (o *Openverse) check() error {
	if len(o.Licences) == 0 {
		o.Licences = []string{"by", "by-sa", "cc0", "pdm"}
	}
	for _, licence := range o.Licences {
		switch licence {
		case "by", "by-sa", "by-nc", "by-nc-sa", "cc0", "pdm":
		case "by-nd", "by-nc-nd":
			return fmt.Errorf("images.openverse.licences: %q allows no changes, and the portal crops pictures", licence)
		default:
			return fmt.Errorf("images.openverse.licences: %q is not a licence Openverse knows", licence)
		}
	}
	for _, d := range []struct {
		value *int
		def   int
	}{{&o.Names, 3}, {&o.PerEntry, 4}, {&o.PerCreator, 2}} {
		if *d.value == 0 {
			*d.value = d.def
		}
		if *d.value < 0 {
			return errors.New("images.openverse settings must not be negative")
		}
	}
	if o.Endpoint == "" {
		o.Endpoint = "https://api.openverse.org/v1"
	}
	o.Endpoint = strings.TrimRight(o.Endpoint, "/")
	return nil
}

// checkSearch checks the search, monitoring and finding settings and fills
// in their defaults.
func (p *Portal) checkSearch() error {
	if s := p.Search; s != nil {
		if s.Provider != "brave" {
			return fmt.Errorf("search.provider %q is not one the portal knows; use \"brave\"", s.Provider)
		}
		if s.PricePerQuery <= 0 {
			return errors.New("search needs price_per_query, so that its cost is known")
		}
		if p.Budget.Monthly == 0 {
			return errors.New("search needs a budget.monthly above zero")
		}
		if s.Results == 0 {
			s.Results = 10
		}
		if s.Results < 1 || s.Results > 20 {
			return errors.New("search.results must be between 1 and 20")
		}
		if s.Endpoint == "" {
			s.Endpoint = "https://api.search.brave.com/res/v1/web/search"
		}
		for i, site := range s.SkipSites {
			site = strings.ToLower(strings.TrimSpace(site))
			if site == "" || strings.ContainsAny(site, "/: ") || !strings.Contains(site, ".") {
				return fmt.Errorf("search.skip_sites: %q is not a site such as youtube.com", s.SkipSites[i])
			}
			s.SkipSites[i] = site
		}
	}
	if m := p.Monitoring; m != nil {
		if len(m.Queries) > 0 && p.Search == nil {
			return errors.New("monitoring.queries need search settings")
		}
		if len(m.Queries) == 0 && len(m.Feeds) == 0 {
			return errors.New("monitoring needs queries or feeds")
		}
		for _, q := range m.Queries {
			if strings.TrimSpace(q.Query) == "" {
				return errors.New("monitoring.queries must not be empty")
			}
		}
		for _, f := range m.Feeds {
			if u, err := url.Parse(f.URL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return fmt.Errorf("monitoring.feeds: %q is not a web address", f.URL)
			}
		}
		switch m.Freshness {
		case "", "pd", "pw", "pm", "py":
		default:
			return errors.New(`monitoring.freshness must be "pd", "pw", "pm" or "py"`)
		}
		if m.EveryHours == 0 {
			m.EveryHours = 24
		}
		if m.MaxNew == 0 {
			m.MaxNew = 20
		}
		if m.EveryHours < 1 || m.MaxNew < 1 {
			return errors.New("monitoring.every_hours and max_new must be positive")
		}
	}
	if f := p.Finding; f != nil {
		if p.Search == nil {
			return errors.New("finding needs search settings")
		}
		if f.Names == 0 {
			f.Names = 3
		}
		if f.MaxNew == 0 {
			f.MaxNew = 10
		}
		if f.Names < 1 || f.MaxNew < 1 {
			return errors.New("finding.names and max_new must be positive")
		}
	}
	if p.Budget.Monitoring == 0 {
		p.Budget.Monitoring = p.Budget.Monthly / 2
	}
	if p.Budget.Monitoring < 0 || p.Budget.Monitoring > p.Budget.Monthly {
		return errors.New("budget.monitoring must be between zero and budget.monthly")
	}
	if p.Budget.Curation == 0 {
		p.Budget.Curation = p.Budget.Monthly / 2
	}
	if p.Budget.Curation < 0 || p.Budget.Curation > p.Budget.Monthly {
		return errors.New("budget.curation must be between zero and budget.monthly")
	}
	return nil
}
