package server

import (
	"encoding/json"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHandleFavicon(t *testing.T) {
	server := testServer(t, mockStoreEmpty())
	req := httptest.NewRequest("GET", "/favicon.svg", nil)
	w := httptest.NewRecorder()
	server.handleFavicon(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "image/svg+xml", w.Header().Get("Content-Type"))
	assert.NotEmpty(t, w.Body.Bytes(), "favicon body should not be empty")
}

func TestHomeScreenIconsNeedNoSignIn(t *testing.T) {
	server := testServer(t, mockStoreEmpty())
	handler := server.Handler()
	get := func(path, contentType string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		require.Equal(t, http.StatusOK, w.Code, path)
		assert.Equal(t, contentType, w.Header().Get("Content-Type"), path)
		return w
	}

	var head strings.Builder
	require.NoError(t, server.templates.ExecuteTemplate(&head, "head", "RSSGrid"))
	assert.Contains(t, head.String(), `<link rel="apple-touch-icon" href="/static/apple-touch-icon.png">`)
	assert.Contains(t, head.String(), `<link rel="manifest" href="/static/manifest.json">`)

	get("/static/apple-touch-icon.png", "image/png")
	var manifest struct{ Icons []struct{ Src, Sizes string } }
	require.NoError(t, json.NewDecoder(get("/static/manifest.json", "application/json").Body).Decode(&manifest))
	require.Len(t, manifest.Icons, 2)
	for _, icon := range manifest.Icons {
		config, err := png.DecodeConfig(get(icon.Src, "image/png").Body)
		require.NoError(t, err, icon.Src)
		assert.Equal(t, icon.Sizes, fmt.Sprintf("%dx%d", config.Width, config.Height))
	}
}

func TestIsPublicPath(t *testing.T) {
	assert.True(t, isPublicPath("/auth/callback"), "auth callback must be public")
	assert.True(t, isPublicPath("/favicon.svg"), "favicon must be public so browsers can fetch it pre-login")
	assert.False(t, isPublicPath("/"), "dashboard must be protected")
	assert.False(t, isPublicPath("/settings"), "settings must be protected")
}
