package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
)

// Location is a place on Earth, in WGS 84 decimal degrees: the reference
// system of GPS, OpenStreetMap and Wikidata. Label tells an entry's
// locations apart, such as "Annex"; it is empty for most.
type Location struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	Label     string  `json:"label,omitempty"`
}

// NewLocation checks coordinates and rounds them to six decimals, about a
// tenth of a metre.
func NewLocation(latitude, longitude float64, label string) (Location, error) {
	// Negated, so that NaN fails too.
	if !(math.Abs(latitude) <= 90) {
		return Location{}, fmt.Errorf("the latitude %v is not between -90 and 90", latitude)
	}
	if !(math.Abs(longitude) <= 180) {
		return Location{}, fmt.Errorf("the longitude %v is not between -180 and 180", longitude)
	}
	round := func(degrees float64) float64 { return math.Round(degrees*1e6) / 1e6 }
	return Location{Latitude: round(latitude), Longitude: round(longitude), Label: label}, nil
}

// MetresTo is the distance to another location along the Earth's surface.
func (l Location) MetresTo(other Location) float64 {
	const earthRadius = 6_371_000
	radians := func(degrees float64) float64 { return degrees * math.Pi / 180 }
	dLat := math.Sin(radians(other.Latitude-l.Latitude) / 2)
	dLon := math.Sin(radians(other.Longitude-l.Longitude) / 2)
	h := dLat*dLat + math.Cos(radians(l.Latitude))*math.Cos(radians(other.Latitude))*dLon*dLon
	return 2 * earthRadius * math.Asin(math.Min(1, math.Sqrt(h)))
}

// setLocations replaces an entry's locations, keeping their order and
// dropping repeated coordinates.
func setLocations(ctx context.Context, tx *sql.Tx, entryID int64, locations []Location) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM entry_locations WHERE entry_id = ?`, entryID); err != nil {
		return err
	}
	for position, l := range locations {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO entry_locations (entry_id, latitude, longitude, label, position) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT DO NOTHING`, entryID, l.Latitude, l.Longitude, l.Label, position); err != nil {
			return err
		}
	}
	return nil
}

// loadLocations fills in the locations of entries.
func (s *Store) loadLocations(ctx context.Context, entries []Entry) error {
	if len(entries) == 0 {
		return nil
	}
	index := make(map[int64]int, len(entries))
	for i, e := range entries {
		index[e.ID] = i
	}
	query := `SELECT entry_id, latitude, longitude, label FROM entry_locations ORDER BY entry_id, position`
	var args []any
	if len(entries) == 1 {
		query = `SELECT entry_id, latitude, longitude, label FROM entry_locations WHERE entry_id = ? ORDER BY position`
		args = append(args, entries[0].ID)
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var l Location
		if err := rows.Scan(&id, &l.Latitude, &l.Longitude, &l.Label); err != nil {
			return err
		}
		if i, ok := index[id]; ok {
			entries[i].Locations = append(entries[i].Locations, l)
		}
	}
	return rows.Err()
}

// A proposed entry's locations are stored as JSON.
func encodeLocations(locations []Location) (string, error) {
	if len(locations) == 0 {
		return "[]", nil
	}
	encoded, err := json.Marshal(locations)
	return string(encoded), err
}

func decodeLocations(stored string) ([]Location, error) {
	var locations []Location
	if err := json.Unmarshal([]byte(stored), &locations); err != nil {
		return nil, fmt.Errorf("stored locations: %w", err)
	}
	return locations, nil
}
