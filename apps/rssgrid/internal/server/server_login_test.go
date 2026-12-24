package server

import (
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"testing"

	"context"
	"github.com/aggregat4/a4s/pkg/auth/session"
	"github.com/aggregat4/a4s/pkg/testing/oidcmock"
	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSignInThroughTheProvider opens the settings page as a browser would:
// the server sends it to the OpenID Provider, records the user it vouches
// for, and returns it to the settings page, where a flash shows once. Then it
// signs out.
func TestSignInThroughTheProvider(t *testing.T) {
	store, cleanup := createTestStore(t)
	t.Cleanup(cleanup)

	app := httptest.NewUnstartedServer(nil)
	appURL := "http://" + app.Listener.Addr().String()
	idp, err := oidcmock.Run("rssgrid", "secret", appURL+"/auth/callback", nil, "")
	require.NoError(t, err)
	t.Cleanup(idp.Close)
	sessions, err := session.NewManager(session.Config{
		IssuerURL:    idp.Issuer(),
		ClientID:     "rssgrid",
		ClientSecret: "secret",
		RedirectURL:  appURL + "/auth/callback",
		SessionKey:   "test-session-key-at-least-32-bytes!!",
		FallbackURL:  "/",
		ResolveUser: func(_ context.Context, idToken *oidc.IDToken) (string, error) {
			return UserForToken(store, idToken)
		},
	})
	require.NoError(t, err)
	srv, err := NewServer(store, sessions)
	require.NoError(t, err)
	app.Config.Handler = srv.Handler()
	app.Start()
	t.Cleanup(app.Close)

	jar, err := cookiejar.New(nil)
	require.NoError(t, err)
	client := &http.Client{Jar: jar}

	res, err := client.Get(appURL + "/settings")
	require.NoError(t, err)
	res.Body.Close()
	require.Equal(t, http.StatusOK, res.StatusCode)
	assert.Equal(t, "/settings", res.Request.URL.Path)

	userID, err := store.GetOrCreateUser("mock-user", idp.Issuer())
	require.NoError(t, err)
	columns, err := store.GetUserColumns(userID)
	require.NoError(t, err)
	assert.NotZero(t, columns)

	res, err = client.PostForm(appURL+"/settings/preferences", url.Values{"postsPerFeed": {"12"}, "columns": {"2"}})
	require.NoError(t, err)
	page, err := io.ReadAll(res.Body)
	res.Body.Close()
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, res.StatusCode)
	assert.Equal(t, "/settings", res.Request.URL.Path)
	assert.Contains(t, string(page), "Preferences updated")
	columns, err = store.GetUserColumns(userID)
	require.NoError(t, err)
	assert.Equal(t, 2, columns)

	res, err = client.Get(appURL + "/settings")
	require.NoError(t, err)
	page, err = io.ReadAll(res.Body)
	res.Body.Close()
	require.NoError(t, err)
	assert.NotContains(t, string(page), "Preferences updated", "a flash shows once")

	// Signing out sends the browser to the provider again.
	assert.Contains(t, string(page), `action="/auth/logout"`)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err = client.PostForm(appURL+"/auth/logout", nil)
	require.NoError(t, err)
	res.Body.Close()
	require.Equal(t, http.StatusFound, res.StatusCode)
	res, err = client.Get(appURL + "/settings")
	require.NoError(t, err)
	res.Body.Close()
	require.Equal(t, http.StatusFound, res.StatusCode)
	location, err := res.Location()
	require.NoError(t, err)
	assert.Equal(t, "/auth", location.Path)
}
