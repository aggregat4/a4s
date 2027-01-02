package seed

import (
	"regexp"
	"sort"
	"strconv"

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
