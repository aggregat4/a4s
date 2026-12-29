package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestEveryResponseHasSecurityHeaders(t *testing.T) {
	handler := testServer(t, mockStoreEmpty()).Handler()
	// A public file, a redirect to sign in, and a rejected cross-site post.
	favicon := httptest.NewRequest("GET", "/favicon.svg", nil)
	dashboard := httptest.NewRequest("GET", "/", nil)
	crossSite := httptest.NewRequest("POST", "/settings/feeds", nil)
	crossSite.Header.Set("Sec-Fetch-Site", "cross-site")

	for _, req := range []*http.Request{favicon, dashboard, crossSite} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		policy := w.Header().Get("Content-Security-Policy")
		assert.Contains(t, policy, "default-src 'self'", req.URL.Path)
		assert.NotContains(t, policy, "unsafe-inline", req.URL.Path)
		// The dashboard shows posts in a frame of its own.
		assert.Contains(t, policy, "frame-ancestors 'self'", req.URL.Path)
		assert.Contains(t, policy, "require-trusted-types-for 'script'; trusted-types 'none'", req.URL.Path)
		assert.Equal(t, "nosniff", w.Header().Get("X-Content-Type-Options"), req.URL.Path)
		assert.Equal(t, "same-origin", w.Header().Get("Referrer-Policy"), req.URL.Path)
	}
}
