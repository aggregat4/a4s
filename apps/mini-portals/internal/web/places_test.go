package web

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/places"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/webapi"
)

type fakePlaces map[string][]places.Place

func (f fakePlaces) Find(_ context.Context, names []string) ([]places.Place, error) {
	if names[0] == "broken" {
		return nil, errors.New("down")
	}
	if names[0] == "paused" {
		return nil, &webapi.PausedError{Until: time.Now().Add(90 * time.Second)}
	}
	return f[names[0]], nil
}

func TestCuratorsFindPlaces(t *testing.T) {
	p := newPortal(t, openStore(t), Config{DevUser: "curator", Places: fakePlaces{
		"Benesse House": {{Name: "Oval", Address: "Oval, Naoshima", Latitude: 34.4, Longitude: 133.9}},
	}})
	found := p.get("/curate/places?name=+&name=Benesse+House")
	assert.Equal(t, http.StatusOK, found.status)
	assert.JSONEq(t, `[{"name":"Oval","address":"Oval, Naoshima","latitude":34.4,"longitude":133.9}]`, found.body)
	assert.JSONEq(t, `[]`, p.get("/curate/places?name=Nowhere").body)
	assert.Equal(t, http.StatusBadRequest, p.get("/curate/places?name=").status)
	assert.Equal(t, http.StatusBadGateway, p.get("/curate/places?name=broken").status)
	paused := p.get("/curate/places?name=paused")
	assert.Equal(t, http.StatusServiceUnavailable, paused.status)
	assert.Equal(t, "120", paused.header.Get("Retry-After"))
	assert.Contains(t, paused.body, "asks for a pause. Try again in 2 min.")
	assert.Equal(t, http.StatusNotFound, newDevPortal(t).get("/curate/places?name=A").status)
}
