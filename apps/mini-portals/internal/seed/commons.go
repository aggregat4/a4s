package seed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/commons"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/fetch"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
)

// Commons reads a portal's works from a category on Wikimedia Commons whose
// subcategories are one work each, such as "Buildings by Andō Tadao".
// Wikidata says more about those that are linked to it.
type Commons struct {
	wikidata *Seeder
	fetcher  *fetch.Fetcher
	api      string
	category string
}

// NewCommons returns a reader of a category, by its name without the
// "Category:" in front. api is the address of Commons' API; its calls take
// their turn with the fetcher's other requests to Wikimedia.
func NewCommons(wikidata *Seeder, fetcher *fetch.Fetcher, api, category string) *Commons {
	return &Commons{wikidata: wikidata, fetcher: fetcher, api: api, category: category}
}

// qualifier is what a category's name ends with to tell it from others, as
// in "Honpukuji (Awaji)".
var qualifier = regexp.MustCompile(`\s*\([^()]*\)$`)

// maxRounds bounds the calls for one category, of up to 500 works each.
const maxRounds = 10

// subcategory is what Commons says about one work's category.
type subcategory struct {
	Title     string `json:"title"`
	PageProps struct {
		Item string `json:"wikibase_item"`
	} `json:"pageprops"`
	Coordinates []struct {
		Latitude  float64 `json:"lat"`
		Longitude float64 `json:"lon"`
	} `json:"coordinates"`
	Info struct {
		Files int `json:"files"`
	} `json:"categoryinfo"`
}

// Proposals reads the works, by name. Each has its category as its source,
// and as the place to look for its pictures when it has any.
func (c *Commons) Proposals(ctx context.Context) ([]store.EntryProposalInput, error) {
	found, err := c.subcategories(ctx)
	if err != nil {
		return nil, err
	}
	var items []string
	for _, sub := range found {
		if itemPattern.MatchString(sub.PageProps.Item) {
			items = append(items, sub.PageProps.Item)
		}
	}
	works, err := c.wikidata.Describe(ctx, items)
	if err != nil {
		return nil, err
	}
	var proposals []store.EntryProposalInput
	for _, sub := range found {
		name := strings.TrimPrefix(sub.Title, "Category:")
		title := qualifier.ReplaceAllString(name, "")
		if title == "" {
			title = name
		}
		p, ok := works[sub.PageProps.Item]
		if ok {
			p.Aliases = unique(append(p.Aliases, title), p.Title)
		} else {
			p.Title = title
		}
		p.MadeBy = store.FromCommons
		p.SourceURL = commons.CategoryURL(name)
		p.ImageURL = ""
		if sub.Info.Files > 0 {
			p.ImageURL = p.SourceURL
		}
		if len(p.Locations) == 0 {
			for _, at := range sub.Coordinates {
				p.Locations = append(p.Locations, store.Location{Latitude: at.Latitude, Longitude: at.Longitude})
			}
		}
		proposals = append(proposals, p)
	}
	return proposals, nil
}

func (c *Commons) subcategories(ctx context.Context) ([]subcategory, error) {
	query := url.Values{
		"action":        {"query"},
		"format":        {"json"},
		"formatversion": {"2"},
		"generator":     {"categorymembers"},
		"gcmtitle":      {"Category:" + c.category},
		"gcmtype":       {"subcat"},
		"gcmlimit":      {"500"},
		"prop":          {"pageprops|coordinates|categoryinfo"},
		"ppprop":        {"wikibase_item"},
		"colimit":       {"500"},
	}
	// An answer may give some pages' properties in a later round.
	byTitle := map[string]*subcategory{}
	for round := 0; ; round++ {
		if round == maxRounds {
			return nil, fmt.Errorf("the category %q on Wikimedia Commons is too large", c.category)
		}
		file, err := c.fetcher.FetchAPI(ctx, c.api+"?"+query.Encode(), "application/json", 4<<20)
		if err != nil {
			return nil, fmt.Errorf("asking Wikimedia Commons: %w", err)
		}
		var answer struct {
			Error struct {
				Info string `json:"info"`
			} `json:"error"`
			Continue map[string]string `json:"continue"`
			Query    struct {
				Pages []subcategory `json:"pages"`
			} `json:"query"`
		}
		if err := json.Unmarshal(file.Data, &answer); err != nil {
			return nil, fmt.Errorf("reading Wikimedia Commons' answer: %w", err)
		}
		if answer.Error.Info != "" {
			return nil, errors.New("Wikimedia Commons answered: " + answer.Error.Info)
		}
		for _, page := range answer.Query.Pages {
			known := byTitle[page.Title]
			if known == nil {
				byTitle[page.Title] = &page
				continue
			}
			if page.PageProps.Item != "" {
				known.PageProps = page.PageProps
			}
			if len(page.Coordinates) > 0 {
				known.Coordinates = page.Coordinates
			}
			if page.Info.Files > 0 {
				known.Info = page.Info
			}
		}
		if len(answer.Continue) == 0 {
			break
		}
		for key, value := range answer.Continue {
			query.Set(key, value)
		}
	}
	if len(byTitle) == 0 {
		return nil, fmt.Errorf("the category %q on Wikimedia Commons has no subcategories", c.category)
	}
	found := make([]subcategory, 0, len(byTitle))
	for _, sub := range byTitle {
		found = append(found, *sub)
	}
	sort.Slice(found, func(i, j int) bool { return found[i].Title < found[j].Title })
	return found, nil
}
