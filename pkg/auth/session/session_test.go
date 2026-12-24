package session

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"

	baseliboidc "github.com/aggregat4/a4s/pkg/auth/oidc"
	"github.com/aggregat4/a4s/pkg/testing/oidcmock"
	"github.com/coreos/go-oidc/v3/oidc"
)

const testSessionKey = "test-session-key-of-at-least-32-characters"

// signInApp serves an application that signs in through a mock OpenID
// Provider and answers every page with the signed-in user's id.
func signInApp(t *testing.T, configure func(*Config)) *httptest.Server {
	t.Helper()
	app := httptest.NewUnstartedServer(nil)
	appURL := "http://" + app.Listener.Addr().String()
	idp, err := oidcmock.Run("app", "secret", appURL+"/auth/callback", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(idp.Close)

	cfg := Config{
		IssuerURL:    idp.Issuer(),
		ClientID:     "app",
		ClientSecret: "secret",
		RedirectURL:  appURL + "/auth/callback",
		SessionKey:   testSessionKey,
		FallbackURL:  "/",
	}
	if configure != nil {
		configure(&cfg)
	}
	manager, err := NewManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/auth/callback", manager.CallbackHandler())
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		userID, _ := UserIDFromContext(r.Context())
		io.WriteString(w, userID)
	})
	skipCallback := func(r *http.Request) bool { return r.URL.Path == "/auth/callback" }
	app.Config.Handler = manager.OIDCMiddleware(skipCallback)(manager.WithUser(mux))
	app.Start()
	t.Cleanup(app.Close)
	return app
}

func signIn(t *testing.T, app *httptest.Server) string {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar}
	res, err := client.Get(app.URL + "/page")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", res.StatusCode, body)
	}
	if res.Request.URL.Path != "/page" {
		t.Errorf("signed in to %s, want /page", res.Request.URL.Path)
	}
	return string(body)
}

func TestSignInRecordsTheSubject(t *testing.T) {
	app := signInApp(t, nil)
	if got := signIn(t, app); got != "mock-user" {
		t.Errorf("user %q, want the subject mock-user", got)
	}
}

// Browsers read an address that starts with two slashes, or a slash and a
// backslash, as another site.
func TestSignInStaysOnTheApplicationsSite(t *testing.T) {
	app := signInApp(t, nil)
	for path, want := range map[string]string{
		"//evil.example/page":    "/evil.example/page",
		"///evil.example/page":   "/evil.example/page",
		"//evil.example/?a=b//c": "/evil.example/?a=b//c",
		"/\\evil.example/page":   "/%5Cevil.example/page",
		"/page?next=//elsewhere": "/page?next=//elsewhere",
	} {
		jar, err := cookiejar.New(nil)
		if err != nil {
			t.Fatal(err)
		}
		var landed string
		client := &http.Client{Jar: jar, CheckRedirect: func(req *http.Request, via []*http.Request) error {
			// The callback's own redirect is where the user ends up.
			if via[len(via)-1].URL.Path == "/auth/callback" {
				landed = req.URL.String()
				return http.ErrUseLastResponse
			}
			return nil
		}}
		res, err := client.Get(app.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if landed != app.URL+want {
			t.Errorf("a sign-in from %s ends at %q, want %q", path, landed, app.URL+want)
		}
	}
}

func TestSignInRecordsTheUserTheApplicationResolves(t *testing.T) {
	var issuer string
	app := signInApp(t, func(cfg *Config) {
		cfg.ResolveUser = func(_ context.Context, idToken *oidc.IDToken) (string, error) {
			issuer = idToken.Issuer
			return "local-" + idToken.Subject, nil
		}
	})
	if got := signIn(t, app); got != "local-mock-user" {
		t.Errorf("user %q, want local-mock-user", got)
	}
	if issuer == "" {
		t.Error("ResolveUser did not get the token's issuer")
	}
}

func TestSignInFailsWhenTheApplicationCannotResolveTheUser(t *testing.T) {
	app := signInApp(t, func(cfg *Config) {
		cfg.ResolveUser = func(context.Context, *oidc.IDToken) (string, error) {
			return "", context.DeadlineExceeded
		}
	})
	jar, _ := cookiejar.New(nil)
	res, err := (&http.Client{Jar: jar}).Get(app.URL + "/page")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusInternalServerError {
		t.Errorf("status %d, want 500", res.StatusCode)
	}
}

// testManager is a Manager for requests that do not reach the provider.
func testManager(t *testing.T, cfg Config) *Manager {
	t.Helper()
	idp, err := oidcmock.Run("app", "secret", "http://app.example/auth/callback", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(idp.Close)
	cfg.IssuerURL = idp.Issuer()
	cfg.ClientID = "app"
	cfg.RedirectURL = "http://app.example/auth/callback"
	if cfg.SessionKey == "" {
		cfg.SessionKey = testSessionKey
	}
	manager, err := NewManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return manager
}

func sessionCookie(t *testing.T, res *http.Response) *http.Cookie {
	t.Helper()
	for _, c := range res.Cookies() {
		if c.Name == baseliboidc.STDSessionCookieName {
			return c
		}
	}
	t.Fatal("no session cookie")
	return nil
}

func TestStartSessionSetsAProtectedCookie(t *testing.T) {
	for _, secure := range []bool{false, true} {
		manager := testManager(t, Config{CookieSecure: secure})
		rec := httptest.NewRecorder()
		if err := manager.StartSession(rec, httptest.NewRequest(http.MethodGet, "/", nil), "42"); err != nil {
			t.Fatal(err)
		}
		cookie := sessionCookie(t, rec.Result())
		if cookie.Secure != secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode {
			t.Errorf("cookie Secure=%v HttpOnly=%v SameSite=%v, want Secure=%v, HttpOnly, Lax",
				cookie.Secure, cookie.HttpOnly, cookie.SameSite, secure)
		}

		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.AddCookie(cookie)
		if !manager.IsAuthenticated(req) {
			t.Error("the session cookie does not sign the request in")
		}
	}
}

func TestFlashesAreShownOnce(t *testing.T) {
	manager := testManager(t, Config{})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	if err := manager.StartSession(rec, req, "42"); err != nil {
		t.Fatal(err)
	}
	cookie := sessionCookie(t, rec.Result())

	for _, f := range []Flash{{"success", "Saved"}, {"error", "Feed not found"}} {
		req = httptest.NewRequest(http.MethodGet, "/", nil)
		req.AddCookie(cookie)
		rec = httptest.NewRecorder()
		if err := manager.AddFlash(rec, req, f.Kind, f.Message); err != nil {
			t.Fatal(err)
		}
		cookie = sessionCookie(t, rec.Result())
	}

	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	flashes, err := manager.TakeFlashes(rec, req, "error", "success")
	if err != nil {
		t.Fatal(err)
	}
	want := []Flash{{"error", "Feed not found"}, {"success", "Saved"}}
	if len(flashes) != len(want) || flashes[0] != want[0] || flashes[1] != want[1] {
		t.Errorf("flashes %v, want %v", flashes, want)
	}
	cookie = sessionCookie(t, rec.Result())

	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(cookie)
	if flashes, _ := manager.TakeFlashes(httptest.NewRecorder(), req, "error", "success"); len(flashes) != 0 {
		t.Errorf("flashes %v shown twice", flashes)
	}
	if !manager.IsAuthenticated(req) {
		t.Error("taking the flashes signed the user out")
	}
}

func TestParseSessionKey(t *testing.T) {
	base64Key := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))
	hexKey := "0123456789abcdef0123456789abcdef" // also valid base64, of 24 bytes
	for _, tc := range []struct {
		raw     string
		want    string
		wantErr bool
	}{
		{raw: base64Key, want: strings.Repeat("k", 32)},
		{raw: hexKey, want: hexKey},
		{raw: testSessionKey, want: testSessionKey},
		{raw: "too-short", wantErr: true},
		{raw: base64.StdEncoding.EncodeToString([]byte("short")), wantErr: true},
	} {
		key, err := parseSessionKey(tc.raw)
		if tc.wantErr {
			if err == nil {
				t.Errorf("%q: no error", tc.raw)
			}
			continue
		}
		if err != nil || string(key) != tc.want {
			t.Errorf("%q: key %q, err %v; want %q", tc.raw, key, err, tc.want)
		}
	}
}
