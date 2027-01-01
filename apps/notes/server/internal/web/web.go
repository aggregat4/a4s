// Package web serves the Notes client: the app shell and its assets, and the
// health and version endpoints, and sets the security headers of every
// response.
package web

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/aggregat4/a4s/pkg/httpserver"
)

// The built client, copied here when a release is packaged.
//
//go:embed all:static
var embedded embed.FS

// Embedded returns the client built into the binary. It holds no assets when
// the binary was built without them; NewHandler then reports what is missing.
func Embedded() fs.FS {
	sub, err := fs.Sub(embedded, "static")
	if err != nil {
		panic(err) // The directory is part of the source tree.
	}
	return sub
}

// RequiredAssets are the files the app cannot start or install without.
var RequiredAssets = []string{
	"index.html",
	"main.js",
	"styles.css",
	"sw.js",
	"asset-manifest.json",
	"manifest.json",
	"icons/icon.svg",
	"icons/icon-192.png",
	"icons/icon-512.png",
	"icons/apple-touch-icon.png",
}

// The page may load scripts, styles and images only from its own origin.
// Attachments are shown and played from blobs the page makes. CodeMirror adds
// its base styles as style elements, so styles may be inline.
const contentSecurityPolicy = "default-src 'self'; img-src 'self' data: blob:; media-src 'self' blob:; style-src 'self' 'unsafe-inline'; " +
	"object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// trustedTypesPolicies are the policies the client creates: Lit's own, and the
// one for the service worker in client/src/app/service-worker.ts.
var trustedTypesPolicies = []string{"lit-html", "service-worker"}

type asset struct {
	body        []byte
	etag        string
	contentType string
}

// MissingAssetError says that the client lacks a file it needs.
type MissingAssetError struct{ Path string }

func (e *MissingAssetError) Error() string {
	return fmt.Sprintf("client asset not found: %s (build the client, or set NOTES_STATIC_DIR)", e.Path)
}

// Register adds the client in `client` and the health and version endpoints
// to mux. The client is read once, so every response has a strong ETag and
// an unchanged file is answered with 304 Not Modified.
func Register(mux *http.ServeMux, client fs.FS, version string) error {
	assets, err := loadAssets(client)
	if err != nil {
		return err
	}
	for _, p := range RequiredAssets {
		if _, ok := assets[p]; !ok {
			return &MissingAssetError{Path: p}
		}
	}

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok\n"))
	})
	versionBody, err := json.Marshal(map[string]string{"version": version})
	if err != nil {
		return err
	}
	mux.HandleFunc("GET /version", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(versionBody)
	})
	serve := func(w http.ResponseWriter, r *http.Request, name string) {
		a, ok := assets[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		h := w.Header()
		// The service worker keeps the app for offline use; the browser
		// cache revalidates, so a new release is picked up at once.
		h.Set("Cache-Control", "no-cache")
		h.Set("Content-Type", a.contentType)
		h.Set("ETag", a.etag)
		http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(a.body))
	}
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if name == "" {
			name = "index.html"
		}
		serve(w, r, name)
	})
	// The app's other addresses (notes-spec §9) are its page too; the
	// client draws the view the address names.
	page := func(w http.ResponseWriter, r *http.Request) { serve(w, r, "index.html") }
	mux.HandleFunc("GET /inbox", page)
	mux.HandleFunc("GET /trash", page)
	mux.HandleFunc("GET /new", page)
	mux.HandleFunc("GET /notes/{noteId}", page)
	mux.HandleFunc("GET /notes/{noteId}/write", page)
	mux.HandleFunc("GET /tags/{tag...}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("tag") == "" {
			http.NotFound(w, r)
			return
		}
		page(w, r)
	})
	return nil
}

// Protect rejects cross-origin requests that are not safe (POST and so on),
// since no endpoint is called by other sites, and sets the security headers
// of every response.
func Protect(next http.Handler) http.Handler {
	return httpserver.SecurityHeaders(contentSecurityPolicy, http.NewCrossOriginProtection().Handler(next), trustedTypesPolicies...)
}

func loadAssets(client fs.FS) (map[string]asset, error) {
	assets := map[string]asset{}
	err := fs.WalkDir(client, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		body, err := fs.ReadFile(client, p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(body)
		contentType := mime.TypeByExtension(path.Ext(p))
		if contentType == "" {
			contentType = http.DetectContentType(body)
		}
		assets[p] = asset{body: body, etag: `"` + hex.EncodeToString(sum[:16]) + `"`, contentType: contentType}
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil, &MissingAssetError{Path: "index.html"}
	}
	return assets, err
}
