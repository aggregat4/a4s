package session

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

// tab is a browser tab that stops at the provider, where the user signs in.
type tab struct {
	t      *testing.T
	client *http.Client
}

func newBrowser(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Jar: jar, CheckRedirect: func(req *http.Request, _ []*http.Request) error {
		if req.URL.Path == "/auth" {
			return http.ErrUseLastResponse
		}
		return nil
	}}
}

// open requests a page and returns the provider's address it leads to.
func (b tab) open(method, address string) string {
	b.t.Helper()
	req, err := http.NewRequest(method, address, nil)
	if err != nil {
		b.t.Fatal(err)
	}
	res, err := b.client.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusFound {
		b.t.Fatalf("%s %s: status %d, want a redirect to the provider", method, address, res.StatusCode)
	}
	return res.Header.Get("Location")
}

// get returns where a request ends, with the status and the page.
func (b tab) get(address string) (path string, status int, body string) {
	b.t.Helper()
	res, err := b.client.Get(address)
	if err != nil {
		b.t.Fatal(err)
	}
	defer res.Body.Close()
	content, _ := io.ReadAll(res.Body)
	return res.Request.URL.Path, res.StatusCode, string(content)
}

func TestTabsThatSignInAtTheSameTimeEachReturnToTheirPage(t *testing.T) {
	app := signInApp(t, nil)
	browser := tab{t, newBrowser(t)}
	first := browser.open(http.MethodGet, app.URL+"/first")
	second := browser.open(http.MethodGet, app.URL+"/second")
	for _, attempt := range []struct{ provider, want string }{{second, "/second"}, {first, "/first"}} {
		if path, status, body := browser.get(attempt.provider); path != attempt.want || status != http.StatusOK || body != "mock-user" {
			t.Errorf("ended on %s with status %d: %q, want %s", path, status, body, attempt.want)
		}
	}
}

func TestSignInAfterSendingAFormDoesNotReturnToItsAddress(t *testing.T) {
	app := signInApp(t, nil)
	browser := tab{t, newBrowser(t)}
	provider := browser.open(http.MethodPost, app.URL+"/feeds/1/seen")
	if path, status, _ := browser.get(provider); path != "/" || status != http.StatusOK {
		t.Errorf("ended on %s with status %d, want /", path, status)
	}
}

func TestEveryAttemptToSignInGetsTheFullTime(t *testing.T) {
	app := signInApp(t, nil)
	client := newBrowser(t)
	for range 2 {
		res, err := client.Get(app.URL + "/page")
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		cookies := res.Cookies()
		if len(cookies) != 1 || cookies[0].MaxAge < 3600 {
			t.Fatalf("cookies %v, want one that lasts an hour", cookies)
		}
	}
}

func TestAFailedSignInOffersToTryAgain(t *testing.T) {
	app := signInApp(t, nil)
	started := func(b tab) string {
		provider, err := url.Parse(b.open(http.MethodGet, app.URL+"/page?a=1&b=2"))
		if err != nil {
			t.Fatal(err)
		}
		return url.QueryEscape(provider.Query().Get("state"))
	}
	inTime, late := tab{t, newBrowser(t)}, tab{t, newBrowser(t)}
	for name, attempt := range map[string]struct {
		browser tab
		query   string
	}{
		"the provider refused":      {inTime, "error=access_denied&state=" + started(inTime)},
		"the code is not valid":     {inTime, "code=unknown&state=" + started(inTime)},
		"the attempt took too long": {tab{t, newBrowser(t)}, "code=code&state=" + started(late)},
		"the callback has no state": {inTime, "code=code"},
		"the state is not base64":   {inTime, "code=code&state=x|%25"},
	} {
		path, status, body := attempt.browser.get(app.URL + "/auth/callback?" + attempt.query)
		if path != "/auth/callback" || status != http.StatusUnauthorized {
			t.Errorf("%s: ended on %s with status %d", name, path, status)
		}
		want := `href="/page?a=1&amp;b=2"`
		if strings.HasPrefix(name, "the callback") || strings.HasPrefix(name, "the state") {
			want = `href="/"`
		}
		if !strings.Contains(body, want) {
			t.Errorf("%s: no link %s in %q", name, want, body)
		}
	}
}

// Going back in the browser, or a second tab, can repeat a sign-in that worked.
func TestRepeatingASignInKeepsTheUserSignedIn(t *testing.T) {
	app := signInApp(t, nil)
	browser := tab{t, newBrowser(t)}
	provider := browser.open(http.MethodGet, app.URL+"/page")
	for range 2 {
		if path, status, body := browser.get(provider); path != "/page" || status != http.StatusOK || body != "mock-user" {
			t.Errorf("ended on %s with status %d: %q", path, status, body)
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
		if c.Name == CookieName {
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

// A browser that signs in gets a cookie at the start and others at the end.
func TestEveryCookieOfASignInFollowsTheSetting(t *testing.T) {
	for _, secure := range []bool{true, false} {
		app := signInApp(t, func(cfg *Config) { cfg.CookieSecure = secure })
		client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		// The client keeps no cookies: Go's cookie jar does not send secure
		// ones to this server, which has no HTTPS.
		var cookies []*http.Cookie
		address := app.URL + "/page"
		for range 3 { // the page, the provider and the callback
			req, err := http.NewRequest(http.MethodGet, address, nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, cookie := range cookies {
				req.AddCookie(cookie)
			}
			res, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = res.Body.Close()
			cookies = append(cookies, res.Cookies()...)
			address = res.Header.Get("Location")
		}
		if address != "/page" || len(cookies) != 3 {
			t.Fatalf("the sign-in led to %q with cookies %v", address, cookies)
		}
		for _, cookie := range cookies {
			if cookie.Secure != secure {
				t.Errorf("%s (max age %d): secure = %v, want %v", cookie.Name, cookie.MaxAge, cookie.Secure, secure)
			}
		}
	}
}

func TestASessionInUseIsRenewed(t *testing.T) {
	manager := testManager(t, Config{})
	start := time.Now()
	manager.now = func() time.Time { return start }
	rec := httptest.NewRecorder()
	if err := manager.StartSession(rec, httptest.NewRequest(http.MethodGet, "/", nil), "42"); err != nil {
		t.Fatal(err)
	}
	signedIn := sessionCookie(t, rec.Result())

	request := func(cookie *http.Cookie, handler http.Handler) []*http.Cookie {
		req := httptest.NewRequest(http.MethodPost, "/", nil)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		manager.WithUser(handler).ServeHTTP(rec, req)
		return rec.Result().Cookies()
	}
	showUser := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if userID, _ := UserIDFromContext(r.Context()); userID != "42" {
			t.Errorf("user %q, want 42", userID)
		}
	})

	manager.now = func() time.Time { return start.Add(23 * time.Hour) }
	if cookies := request(signedIn, showUser); len(cookies) != 0 {
		t.Errorf("renewed within a day: %v", cookies)
	}

	manager.now = func() time.Time { return start.Add(25 * time.Hour) }
	cookies := request(signedIn, showUser)
	if len(cookies) != 1 || cookies[0].MaxAge != 30*24*3600 || !cookies[0].HttpOnly {
		t.Fatalf("cookies %v, want a session of 30 days", cookies)
	}
	if again := request(cookies[0], showUser); len(again) != 0 {
		t.Errorf("a session just renewed is renewed again: %v", again)
	}

	// Signing out wins over a renewal in the same response.
	cookies = request(signedIn, manager.LogoutHandler())
	if len(cookies) == 0 || cookies[len(cookies)-1].MaxAge >= 0 {
		t.Errorf("cookies %v after signing out", cookies)
	}

	if cookies := request(nil, http.NotFoundHandler()); len(cookies) != 0 {
		t.Errorf("cookies %v for somebody not signed in", cookies)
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

func TestAnUnreachableProviderIsAnError(t *testing.T) {
	idp := httptest.NewServer(http.NotFoundHandler())
	idp.Close()
	_, err := NewManager(Config{
		IssuerURL:   idp.URL,
		ClientID:    "app",
		RedirectURL: "http://app.example/auth/callback",
	})
	if err == nil || !strings.Contains(err.Error(), idp.URL) {
		t.Fatalf("err = %v, want one that names %s", err, idp.URL)
	}
}

// The environment templates are public, so a key from them protects nothing.
func TestTheExampleSessionKeysAreRefused(t *testing.T) {
	templates, err := filepath.Glob("../../../deploy/env/*.env.example")
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, path := range templates {
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.Lines(string(content)) {
			name, value, _ := strings.Cut(strings.TrimSpace(line), "=")
			if !strings.HasSuffix(name, "_SESSION_KEY") {
				continue
			}
			found++
			_, err := parseSessionKey(value)
			if err == nil || !strings.Contains(err.Error(), "example") {
				t.Errorf("%s of %s: got %v, want an error about the example", name, filepath.Base(path), err)
			}
		}
	}
	if found < 5 {
		t.Errorf("found %d session keys in the templates, want one for each of the 5 applications", found)
	}
}
