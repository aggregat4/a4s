package seed

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
)

// samePlace is how close, in metres, two of an item's coordinates are to be
// one place written down twice, such as from two sources, rather than two
// places.
const samePlace = 250

// pointPattern is a point on Earth as Wikidata writes it, longitude first:
// "Point(135.537222 34.818611)". Coordinates on another globe start with
// the globe's address, and do not match.
var pointPattern = regexp.MustCompile(`^Point\((\S+) (\S+)\)$`)

// LocationsQuery is the SPARQL query for the coordinates of items.
func LocationsQuery(items []string) (string, error) {
	values, err := itemValues(items)
	if err != nil {
		return "", err
	}
	return `SELECT ?item ?coordinates WHERE {
  VALUES ?item {` + values + ` }
  ?item wdt:P625 ?coordinates .
}`, nil
}

// itemValues lists items for a query's VALUES.
func itemValues(items []string) (string, error) {
	var values strings.Builder
	for _, item := range items {
		if !itemPattern.MatchString(item) {
			return "", fmt.Errorf("seed: %q is not a Wikidata item", item)
		}
		values.WriteString(" wd:" + item)
	}
	return values.String(), nil
}

// Locations asks Wikidata where items are. The answer has no entry for an
// item without coordinates.
func (s *Seeder) Locations(ctx context.Context, items []string) (map[string][]store.Location, error) {
	if len(items) == 0 {
		return nil, nil
	}
	query, err := LocationsQuery(items)
	if err != nil {
		return nil, err
	}
	answer, err := s.ask(ctx, query)
	if err != nil {
		return nil, err
	}
	points := map[string][]string{}
	for _, row := range answer.Results.Bindings {
		item := strings.TrimPrefix(row["item"].Value, entityPrefix)
		points[item] = append(points[item], row["coordinates"].Value)
	}
	found := map[string][]store.Location{}
	for item, p := range points {
		if l := locations(p); len(l) > 0 {
			found[item] = l
		}
	}
	return found, nil
}

// locations reads an item's coordinates, one location for each place. They
// are sorted first, so that runs agree.
func locations(points []string) []store.Location {
	sort.Strings(points)
	var found []store.Location
next:
	for _, point := range points {
		location, ok := parsePoint(point)
		if !ok {
			continue
		}
		for _, have := range found {
			if have.MetresTo(location) < samePlace {
				continue next
			}
		}
		found = append(found, location)
	}
	return found
}

func parsePoint(point string) (store.Location, bool) {
	match := pointPattern.FindStringSubmatch(point)
	if match == nil {
		return store.Location{}, false
	}
	longitude, err := strconv.ParseFloat(match[1], 64)
	if err != nil {
		return store.Location{}, false
	}
	latitude, err := strconv.ParseFloat(match[2], 64)
	if err != nil {
		return store.Location{}, false
	}
	location, err := store.NewLocation(latitude, longitude, "")
	return location, err == nil
}
