package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/aggregat4/a4s/apps/notes/server/internal/store"
	"github.com/aggregat4/a4s/apps/notes/server/internal/web"
	"github.com/aggregat4/a4s/pkg/auth/session"
	"github.com/aggregat4/a4s/pkg/testing/oidcmock"
)

func client() fstest.MapFS {
	files := fstest.MapFS{}
	for _, p := range web.RequiredAssets {
		files[p] = &fstest.MapFile{Data: []byte(p)}
	}
	files["index.html"] = &fstest.MapFile{Data: []byte("<!doctype html><title>Notes</title>")}
	return files
}

func openStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// browser is an HTTP client that keeps cookies and sends what a browser
// sends with a same-origin request or a page navigation.
func browser(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Jar: jar}
}

func request(t *testing.T, c *http.Client, method, url string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	if method == http.MethodGet {
		req.Header.Set("Accept", "text/html")
	}
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	return res, string(body)
}

func account(t *testing.T, c *http.Client, base string) string {
	t.Helper()
	res, body := request(t, c, http.MethodGet, base+"/api/session")
	if res.StatusCode != http.StatusOK {
		return ""
	}
	var s struct{ Account string }
	if err := json.Unmarshal([]byte(body), &s); err != nil {
		t.Fatal(err)
	}
	return s.Account
}

func TestSigningInThroughTheOpenIDProvider(t *testing.T) {
	srv := httptest.NewUnstartedServer(nil)
	idp, err := oidcmock.Run("notes", "secret", "http://"+srv.Listener.Addr().String()+"/auth/callback", map[string]any{"sub": "ann-sub"}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer idp.Close()
	auth, err := session.NewManager(session.Config{
		IssuerURL: idp.Issuer(), ClientID: "notes", ClientSecret: "secret",
		RedirectURL: "http://" + srv.Listener.Addr().String() + "/auth/callback", FallbackURL: "/",
	})
	if err != nil {
		t.Fatal(err)
	}
	h, err := New(Config{Client: client(), Version: "test", Store: openStore(t), Auth: auth})
	if err != nil {
		t.Fatal(err)
	}
	srv.Config.Handler = h
	srv.Start()
	defer srv.Close()

	c := browser(t)
	// The app opens without signing in; only syncing needs it.
	if res, body := request(t, c, http.MethodGet, srv.URL+"/"); res.StatusCode != http.StatusOK || !strings.Contains(body, "<title>Notes</title>") {
		t.Fatalf("app shell = %d %q", res.StatusCode, body)
	}
	if got := account(t, c, srv.URL); got != "" {
		t.Fatalf("signed in as %q before signing in", got)
	}
	res, body := request(t, c, http.MethodGet, srv.URL+"/auth/login")
	if res.StatusCode != http.StatusOK || res.Request.URL.Path != "/" || !strings.Contains(body, "<title>Notes</title>") {
		t.Fatalf("sign-in ended at %s with %d", res.Request.URL, res.StatusCode)
	}
	if got := account(t, c, srv.URL); got != "ann-sub" {
		t.Fatalf("account = %q, want ann-sub", got)
	}
	// Simulating a restore is for dev mode only.
	if res, _ := request(t, c, http.MethodPost, srv.URL+"/dev/restore?keep=0"); res.StatusCode == http.StatusNoContent {
		t.Fatal("a restore was simulated outside dev mode")
	}
	request(t, c, http.MethodPost, srv.URL+"/auth/logout")
	if got := account(t, c, srv.URL); got != "" {
		t.Fatalf("still signed in as %q after signing out", got)
	}
}

func devServer(t *testing.T) *httptest.Server {
	t.Helper()
	h, err := New(Config{Client: client(), Version: "test", Store: openStore(t), DevUser: "dev-user"})
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return s
}

func TestSigningInAndOutInDevMode(t *testing.T) {
	s := devServer(t)
	c := browser(t)
	if got := account(t, c, s.URL); got != "" {
		t.Fatalf("signed in as %q without the cookie", got)
	}
	request(t, c, http.MethodGet, s.URL+"/auth/login")
	if got := account(t, c, s.URL); got != "dev-user" {
		t.Fatalf("account = %q, want dev-user", got)
	}
	request(t, c, http.MethodPost, s.URL+"/auth/logout")
	if got := account(t, c, s.URL); got != "" {
		t.Fatalf("still signed in as %q", got)
	}

	// A test that is its own user keeps that user when it signs in.
	c = browser(t)
	req, _ := http.NewRequest(http.MethodGet, s.URL+"/auth/login", nil)
	req.AddCookie(&http.Cookie{Name: session.DevUserCookie, Value: "e2e-7"})
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if got := res.Request.Header.Get("Cookie"); !strings.Contains(got, "e2e-7") {
		t.Fatalf("cookie after signing in = %q", got)
	}
}

func TestCrossSiteWritesAreRejected(t *testing.T) {
	s := devServer(t)
	data := []byte("a photo")
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	for _, w := range []struct {
		method, path, body string
		ok                 int
	}{
		{http.MethodPost, "/sync/push", `{"account":"e2e","ops":[]}`, http.StatusOK},
		{http.MethodPut, "/attachments/" + hash, string(data), http.StatusNoContent},
		{http.MethodPost, "/attachments/missing", `{"hashes":[]}`, http.StatusOK},
		{http.MethodPost, "/api/share-tokens", `{"label":"iPhone","timeZone":"UTC"}`, http.StatusCreated},
	} {
		send := func(site string) int {
			req, _ := http.NewRequest(w.method, s.URL+w.path, strings.NewReader(w.body))
			req.Header.Set("Sec-Fetch-Site", site)
			req.AddCookie(&http.Cookie{Name: session.DevUserCookie, Value: "e2e"})
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			return res.StatusCode
		}
		if got := send("cross-site"); got != http.StatusForbidden {
			t.Errorf("cross-site %s %s = %d, want 403", w.method, w.path, got)
		}
		if got := send("same-origin"); got != w.ok {
			t.Errorf("same-origin %s %s = %d, want %d", w.method, w.path, got, w.ok)
		}
	}
}

// The iOS Shortcut is not a browser: it sends no Origin or Sec-Fetch-Site,
// so cross-origin protection lets its share through.
func TestTheShortcutsShareIsNotCrossSite(t *testing.T) {
	s := devServer(t)
	req, _ := http.NewRequest(http.MethodPost, s.URL+"/api/share-tokens", strings.NewReader(`{"label":"iPhone","timeZone":"UTC"}`))
	req.AddCookie(&http.Cookie{Name: session.DevUserCookie, Value: "e2e"})
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var created struct{ Token string }
	_ = json.NewDecoder(res.Body).Decode(&created)
	res.Body.Close()

	req, _ = http.NewRequest(http.MethodPost, s.URL+"/api/share", strings.NewReader("text=hello"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Authorization", "Bearer "+created.Token)
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		t.Errorf("share = %d, want 201", res.StatusCode)
	}
}
