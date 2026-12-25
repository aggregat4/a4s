package oidc

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/aggregat4/a4s/pkg/testing/oidcmock"
	"github.com/stretchr/testify/require"
)

func TestMiddlewareReusesInFlightStateCookie(t *testing.T) {
	idp, err := oidcmock.Run("client", "secret", "http://127.0.0.1/callback", nil, "")
	require.NoError(t, err)
	defer idp.Close()

	cfg, err := CreateOidcConfiguration(idp.Issuer(), "client", "secret", "http://127.0.0.1/callback", false)
	require.NoError(t, err)
	neverAuthenticated := func(r *http.Request) bool { return false }
	neverSkipped := func(r *http.Request) bool { return false }
	handler := cfg.CreateOidcAuthenticationMiddleware(neverAuthenticated, neverSkipped)(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}),
	)

	first := httptest.NewRecorder()
	handler.ServeHTTP(first, httptest.NewRequest(http.MethodGet, "/first", nil))
	require.Equal(t, http.StatusFound, first.Code)

	cookies := first.Result().Cookies()
	require.Len(t, cookies, 1)
	stateCookie := cookies[0]
	require.Equal(t, oidcStateCookieName, stateCookie.Name)

	firstNonce, firstPage, _ := strings.Cut(stateFromLocation(t, first), "|")
	require.Equal(t, stateCookie.Value, firstNonce)

	// A second unauthenticated request (for example in another tab while the
	// user is still at the identity provider) must not invalidate the first.
	second := httptest.NewRecorder()
	secondRequest := httptest.NewRequest(http.MethodGet, "/second", nil)
	secondRequest.AddCookie(stateCookie)
	handler.ServeHTTP(second, secondRequest)
	require.Equal(t, http.StatusFound, second.Code)
	require.Equal(t, stateCookie.Value, second.Result().Cookies()[0].Value)
	secondNonce, secondPage, _ := strings.Cut(stateFromLocation(t, second), "|")
	require.Equal(t, firstNonce, secondNonce)
	require.NotEqual(t, firstPage, secondPage)
}

func stateFromLocation(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()

	location := rec.Header().Get("Location")
	require.NotEmpty(t, location)

	parsed, err := url.Parse(location)
	require.NoError(t, err)
	state := parsed.Query().Get("state")
	require.NotEmpty(t, state)
	return state
}
