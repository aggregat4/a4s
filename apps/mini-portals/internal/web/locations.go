package web

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
)

// maxLocations bounds an entry's locations.
const maxLocations = 50

// locationPattern is a location as a curator types it, or pastes it from a
// map: latitude, longitude, and perhaps a label.
var locationPattern = regexp.MustCompile(`^([+-]?\d+(?:\.\d+)?)°?\s*,\s*([+-]?\d+(?:\.\d+)?)°?(?:[\s,]+(\S.*))?$`)

// formLocations reads locations, one per line.
func formLocations(r *http.Request) ([]store.Location, error) {
	var locations []store.Location
	for line := range strings.SplitSeq(r.PostFormValue("locations"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		location, err := parseLocation(line)
		if err != nil {
			return nil, err
		}
		locations = append(locations, location)
	}
	if len(locations) > maxLocations {
		return nil, formError("An entry has at most " + strconv.Itoa(maxLocations) + " locations.")
	}
	return locations, nil
}

func parseLocation(line string) (store.Location, error) {
	match := locationPattern.FindStringSubmatch(line)
	if match == nil {
		return store.Location{}, formError("The location “" + line + "” is not a latitude and a longitude such as 34.8186, 135.5372.")
	}
	if utf8.RuneCountInString(match[3]) > maxTitle {
		return store.Location{}, formError("A location's label is longer than " + strconv.Itoa(maxTitle) + " characters.")
	}
	latitude, err := strconv.ParseFloat(match[1], 64)
	if err != nil {
		return store.Location{}, formError("The location “" + line + "” cannot be read.")
	}
	longitude, err := strconv.ParseFloat(match[2], 64)
	if err != nil {
		return store.Location{}, formError("The location “" + line + "” cannot be read.")
	}
	location, err := store.NewLocation(latitude, longitude, match[3])
	if err != nil {
		return store.Location{}, formError("The location “" + line + "” is not on the map: " + err.Error() + ". The latitude comes first.")
	}
	return location, nil
}

func formatDegrees(degrees float64) string { return strconv.FormatFloat(degrees, 'f', -1, 64) }

// coordinates writes a location's latitude and longitude as formLocations
// reads them.
func coordinates(l store.Location) string {
	return formatDegrees(l.Latitude) + ", " + formatDegrees(l.Longitude)
}

// joinLocations writes locations for a form, one per line.
func joinLocations(locations []store.Location) string {
	lines := make([]string, len(locations))
	for i, l := range locations {
		lines[i] = strings.TrimSpace(coordinates(l) + " " + l.Label)
	}
	return strings.Join(lines, "\n")
}

// mapURL is the location on openstreetmap.org, with a marker.
func mapURL(l store.Location) string {
	lat, lon := formatDegrees(l.Latitude), formatDegrees(l.Longitude)
	return "https://www.openstreetmap.org/?mlat=" + lat + "&mlon=" + lon + "#map=17/" + lat + "/" + lon
}
