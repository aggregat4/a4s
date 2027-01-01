package web

import (
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func client() fstest.MapFS {
	files := fstest.MapFS{}
	for _, p := range RequiredAssets {
		files[p] = &fstest.MapFile{Data: []byte("content of " + p)}
	}
	files["index.html"] = &fstest.MapFile{Data: []byte("<!doctype html><title>Notes</title>")}
	return files
}

// newHandler serves a client as the server does, without its other routes.
func newHandler(client fs.FS, version string) (http.Handler, error) {
	mux := http.NewServeMux()
	if err := Register(mux, client, version); err != nil {
		return nil, err
	}
	return Protect(mux), nil
}

func newServer(t *testing.T) *httptest.Server {
	t.Helper()
	h, err := newHandler(client(), "v1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return s
}

func get(t *testing.T, s *httptest.Server, path string, header http.Header) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, s.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range header {
		req.Header[k] = v
	}
	res, err := s.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res, string(body)
}

func TestServesTheAppShellAtTheRoot(t *testing.T) {
	s := newServer(t)
	res, body := get(t, s, "/", nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(body, "<title>Notes</title>") {
		t.Fatalf("GET / = %d %q", res.StatusCode, body)
	}
	// The app's other addresses are the same page (notes-spec §9).
	for _, path := range []string{"/inbox", "/inbox?q=garden", "/notes/01JDE2Q7K0000000000000000A?q=x", "/notes/01JDE2Q7K0000000000000000A/write", "/trash", "/trash?q=hose", "/tags/house", "/tags/house/garden?q=roses", "/tags/gr%C3%B6%C3%9Fe", "/new"} {
		if res, page := get(t, s, path, nil); res.StatusCode != http.StatusOK || page != body {
			t.Errorf("GET %s = %d %q, want the app's page", path, res.StatusCode, page)
		}
	}
	if got := res.Header.Get("Content-Type"); got != "text/html; charset=utf-8" {
		t.Errorf("Content-Type = %q", got)
	}
	if got := res.Header.Get("Cache-Control"); got != "no-cache" {
		t.Errorf("Cache-Control = %q", got)
	}
	if !strings.Contains(res.Header.Get("Content-Security-Policy"), "default-src 'self'") {
		t.Errorf("missing CSP: %q", res.Header.Get("Content-Security-Policy"))
	}
	if got := res.Header.Get("Content-Security-Policy"); !strings.Contains(got, "require-trusted-types-for 'script'; trusted-types lit-html service-worker") {
		t.Errorf("Trusted Types are not enforced: %q", got)
	}
	if got := res.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q", got)
	}
}

func TestServesAssetsWithTheirTypes(t *testing.T) {
	s := newServer(t)
	for path, want := range map[string]string{
		"/main.js":                    "text/javascript; charset=utf-8",
		"/styles.css":                 "text/css; charset=utf-8",
		"/manifest.json":              "application/json",
		"/icons/icon-192.png":         "image/png",
		"/icons/icon.svg":             "image/svg+xml",
		"/sw.js":                      "text/javascript; charset=utf-8",
		"/asset-manifest.json":        "application/json",
		"/icons/apple-touch-icon.png": "image/png",
	} {
		res, body := get(t, s, path, nil)
		if res.StatusCode != http.StatusOK || body != "content of "+strings.TrimPrefix(path, "/") {
			t.Errorf("GET %s = %d %q", path, res.StatusCode, body)
		}
		if got := res.Header.Get("Content-Type"); got != want {
			t.Errorf("GET %s: Content-Type = %q, want %q", path, got, want)
		}
	}
}

func TestAnUnchangedAssetIsNotSentAgain(t *testing.T) {
	s := newServer(t)
	res, _ := get(t, s, "/main.js", nil)
	etag := res.Header.Get("ETag")
	if etag == "" {
		t.Fatal("no ETag")
	}
	res, body := get(t, s, "/main.js", http.Header{"If-None-Match": {etag}})
	if res.StatusCode != http.StatusNotModified || body != "" {
		t.Fatalf("revalidation = %d %q", res.StatusCode, body)
	}
	other, _ := get(t, s, "/styles.css", nil)
	if other.Header.Get("ETag") == etag {
		t.Error("different files share an ETag")
	}
}

func TestUnknownPathsAreNotFound(t *testing.T) {
	s := newServer(t)
	for _, path := range []string{"/nothing.js", "/notes", "/notes/", "/notes/a/b", "/notes/a/write/b", "/inbox/x", "/tags", "/tags/", "/trash/x", "/new/x", "/../go.mod", "/.gitkeep"} {
		if res, _ := get(t, s, path, nil); res.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, res.StatusCode)
		}
	}
}

// The share target is the service worker's (notes-spec §8): the server
// does not take shares.
func TestTheServerDoesNotTakeShares(t *testing.T) {
	s := newServer(t)
	res, err := s.Client().Post(s.URL+"/share", "multipart/form-data; boundary=x", strings.NewReader("--x--\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST /share = %d, want 405", res.StatusCode)
	}
}

func TestHealthAndVersion(t *testing.T) {
	s := newServer(t)
	if res, body := get(t, s, "/healthz", nil); res.StatusCode != http.StatusOK || body != "ok\n" {
		t.Errorf("GET /healthz = %d %q", res.StatusCode, body)
	}
	if res, body := get(t, s, "/version", nil); res.StatusCode != http.StatusOK || body != `{"version":"v1.2.3"}` {
		t.Errorf("GET /version = %d %q", res.StatusCode, body)
	}
}

func TestCrossSitePostsAreRejected(t *testing.T) {
	s := newServer(t)
	post := func(site string) int {
		req, err := http.NewRequest(http.MethodPost, s.URL+"/", strings.NewReader("x"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Sec-Fetch-Site", site)
		res, err := s.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if got := post("cross-site"); got != http.StatusForbidden {
		t.Errorf("cross-site POST = %d, want 403", got)
	}
	// A same-origin request passes the check and reaches the routes, which
	// accept no POST.
	if got := post("same-origin"); got != http.StatusMethodNotAllowed {
		t.Errorf("same-origin POST = %d, want 405", got)
	}
}

func TestAClientWithoutRequiredAssetsIsRefused(t *testing.T) {
	files := client()
	delete(files, "sw.js")
	_, err := newHandler(files, "dev")
	var missing *MissingAssetError
	if !errors.As(err, &missing) || missing.Path != "sw.js" {
		t.Fatalf("err = %v, want a missing sw.js", err)
	}
	// The binary built without a client has only the placeholder files.
	if _, err := newHandler(Embedded(), "dev"); !errors.As(err, &missing) {
		t.Fatalf("embedded placeholder: err = %v", err)
	}
}
