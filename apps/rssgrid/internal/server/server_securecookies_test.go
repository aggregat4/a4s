package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	baseliboidc "github.com/aggregat4/a4s/pkg/auth/oidc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// flashCookie returns the session cookie that writing a flash sets on a
// server with the given secure-cookies setting.
func flashCookie(t *testing.T, secureCookies bool) *http.Cookie {
	t.Helper()
	store, cleanup := createTestStore(t)
	t.Cleanup(cleanup)
	srv, err := NewServer(store, testSessions(t, store, secureCookies))
	require.NoError(t, err)

	w := httptest.NewRecorder()
	srv.addSuccessFlash(w, httptest.NewRequest("GET", "/", nil), "hello")
	for _, c := range w.Result().Cookies() {
		if c.Name == baseliboidc.STDSessionCookieName {
			return c
		}
	}
	t.Fatal("expected a session cookie to be set")
	return nil
}

func TestNewServer_SecureCookiesFalse(t *testing.T) {
	cookie := flashCookie(t, false)
	assert.False(t, cookie.Secure, "Secure should be false when SecureCookies is false")
	assert.True(t, cookie.HttpOnly, "HttpOnly should always be true")
	assert.Equal(t, http.SameSiteLaxMode, cookie.SameSite)
}

func TestNewServer_SecureCookiesTrue(t *testing.T) {
	cookie := flashCookie(t, true)
	assert.True(t, cookie.Secure, "Secure should be true when SecureCookies is true")
	assert.True(t, cookie.HttpOnly, "HttpOnly should always be true")
	assert.Equal(t, http.SameSiteLaxMode, cookie.SameSite)
}
