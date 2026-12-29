// Command server serves Tasklists and syncs its lists. It is released as
// `tasklists`.
//
// Configuration comes from the environment:
//
//	PORT                  the port to listen on (default 8080)
//	TASKLISTS_DB_PATH     the SQLite database (default data/tasklists.db)
//	TASKLISTS_STATIC_DIR  serve the client from this directory instead of the
//	                      one built into the binary
//	TASKLISTS_AUTH_MODE   "oidc" (default) or "dev"
//
// Signing in through the OpenID Provider (TASKLISTS_AUTH_MODE=oidc):
//
//	OIDC_ISSUER_URL, OIDC_CLIENT_ID, OIDC_CLIENT_SECRET, OIDC_REDIRECT_URL
//	TASKLISTS_SESSION_KEY    at least 32 bytes, or base64 of them; without it
//	                         sessions end when the server restarts
//	TASKLISTS_COOKIE_SECURE  "false" to allow the session cookie over plain HTTP
//	TASKLISTS_COOKIE_DOMAIN  shares the session cookie with subdomains
//
// In dev mode, the user is the a4_dev_user cookie, or else TASKLISTS_DEV_USER
// (default dev-user).
package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/aggregat4/a4s/apps/tasklists/server/internal/httpapi"
	"github.com/aggregat4/a4s/apps/tasklists/server/internal/storage"
	"github.com/aggregat4/a4s/pkg/auth/session"
	"github.com/aggregat4/a4s/pkg/env"
	"github.com/aggregat4/a4s/pkg/httpserver"
)

//go:embed all:static
var staticFS embed.FS

var version = "dev"

var requiredStaticAssets = []string{
	"index.html",
	"styles.css",
	"manifest.json",
	"sw.js",
	"entrypoints/app.js",
	"icons/icon-192.png",
	"icons/icon-512.png",
	"icons/apple-touch-icon.png",
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	if err := checkOldNames(); err != nil {
		return err
	}
	port := env.GetIntFromEnv("PORT", 8080)

	log.Printf("starting tasklists version=%s", version)

	dbPath := env.GetStringFromEnv("TASKLISTS_DB_PATH", filepath.Join("data", "tasklists.db"))
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		return fmt.Errorf("db path error: %w", err)
	}
	store, err := storage.OpenSQLite(dbPath)
	if err != nil {
		return fmt.Errorf("storage error: %w", err)
	}
	defer func() {
		if err := store.Close(); err != nil {
			log.Printf("error closing store: %v", err)
		}
	}()

	if err := store.Init(context.Background()); err != nil {
		return fmt.Errorf("storage init error: %w", err)
	}

	authMode := env.GetStringFromEnv("TASKLISTS_AUTH_MODE", "oidc")
	if authMode != "oidc" && authMode != "dev" {
		return fmt.Errorf(`TASKLISTS_AUTH_MODE must be "oidc" or "dev", not %q`, authMode)
	}
	cookieSecure := os.Getenv("TASKLISTS_COOKIE_SECURE") != "false"

	var authManager *session.Manager
	if authMode == "oidc" {
		var err error
		authManager, err = session.NewManager(session.Config{
			IssuerURL:      os.Getenv("OIDC_ISSUER_URL"),
			ClientID:       os.Getenv("OIDC_CLIENT_ID"),
			ClientSecret:   os.Getenv("OIDC_CLIENT_SECRET"),
			RedirectURL:    os.Getenv("OIDC_REDIRECT_URL"),
			SessionKey:     os.Getenv("TASKLISTS_SESSION_KEY"),
			SessionTTL:     30 * 24 * time.Hour,
			CookieSecure:   cookieSecure,
			CookieSameSite: http.SameSiteLaxMode,
			CookieDomain:   os.Getenv("TASKLISTS_COOKIE_DOMAIN"),
			FallbackURL:    "/",
		})
		if err != nil {
			return fmt.Errorf("sign-in: %w", err)
		}
	}

	mux := http.NewServeMux()
	if authManager != nil {
		mux.Handle("/auth/login", authManager.LoginHandler())
		mux.Handle("/auth/callback", authManager.CallbackHandler())
		mux.Handle("/auth/logout", authManager.LogoutHandler())
	} else {
		mux.HandleFunc("/auth/login", func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			http.Redirect(w, r, "/", http.StatusFound)
		})
		mux.HandleFunc("/auth/logout", func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		})
	}

	broadcaster := httpapi.NewBroadcaster()
	serverAPI := httpapi.NewServer(store, broadcaster, version)
	serverAPI.RegisterRoutes(mux)
	if err := registerStatic(mux); err != nil {
		return fmt.Errorf("static asset error: %w", err)
	}

	// Only the application document is gated by OIDC. Static assets are public
	// and the sync API enforces its own session checks. Gating subresources
	// caused every asset request to mint a new oidc-callback-state-cookie,
	// which invalidated in-flight logins. For the same reason, a shell fetch
	// from the service worker must not start an OIDC flow: only real document
	// navigations redirect.
	authSkipper := func(r *http.Request) bool {
		if !requiresAuthentication(r.URL.Path) {
			return true
		}
		return !isDocumentRequest(r)
	}

	handler := withAccountOnDocument(cookieSecure, mux)
	if authMode == "dev" {
		handler = session.DevUserMiddleware(os.Getenv("TASKLISTS_DEV_USER"))(handler)
	} else {
		handler = authManager.WithUser(handler)
	}
	// Reject cross-origin requests that change data. Browsers mark where a
	// request comes from with Sec-Fetch-Site; without it, Origin must match
	// the Host.
	handler = http.NewCrossOriginProtection().Handler(handler)
	if authMode != "dev" {
		handler = authManager.OIDCMiddleware(authSkipper)(handler)
	}

	server := httpserver.New(":"+strconv.Itoa(port), httpserver.SecurityHeaders(contentSecurityPolicy, handler, trustedTypesPolicies...))
	server.RegisterOnShutdown(broadcaster.Close)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := httpserver.Run(ctx, server); err != nil {
		return fmt.Errorf("server error: %w", err)
	}
	log.Printf("server stopped")
	return nil
}

// contentSecurityPolicy allows only the app's own files. Its stylesheet and
// the drag image have images in data URLs. There is no form-action: Chromium
// also applies it to redirects, and signing out leads to the OpenID Provider.
const contentSecurityPolicy = "default-src 'self'; img-src 'self' data:; object-src 'none'; " +
	"base-uri 'none'; frame-ancestors 'none'"

// trustedTypesPolicies are the policies the client creates: Lit's own, and
// those in client/src/shared/trusted-types.ts.
var trustedTypesPolicies = []string{"lit-html", "task-markup", "service-worker"}

// checkOldNames refuses settings under the names they had up to v1.12.0. With
// the database's path ignored, the server would start with an empty one.
func checkOldNames() error {
	for _, name := range []string{
		"DB_PATH", "STATIC_DIR", "AUTH_MODE", "SESSION_KEY", "COOKIE_SECURE", "COOKIE_DOMAIN",
	} {
		if os.Getenv("SERVER_"+name) != "" && os.Getenv("TASKLISTS_"+name) == "" {
			return fmt.Errorf("the setting SERVER_%s is now TASKLISTS_%s", name, name)
		}
	}
	return nil
}

func registerStatic(mux *http.ServeMux) error {
	// Priority 1: External static directory (for development or custom builds)
	staticDir := os.Getenv("TASKLISTS_STATIC_DIR")
	if staticDir != "" {
		if err := validateStaticAssets(os.DirFS(staticDir)); err != nil {
			return err
		}
		registerStaticDir(mux, staticDir)
		return nil
	}

	// Priority 2: Try embedded static files (for packaged binary)
	if embeddedSub, err := fs.Sub(staticFS, "static"); err == nil {
		if err := validateStaticAssets(embeddedSub); err == nil {
			registerEmbeddedFS(mux, embeddedSub)
			log.Printf("serving embedded static files")
			return nil
		} else {
			return err
		}
	}

	return errors.New("no static assets found; set TASKLISTS_STATIC_DIR or build with embedded assets")
}

func validateStaticAssets(staticFS fs.FS) error {
	for _, assetPath := range requiredStaticAssets {
		if _, err := fs.Stat(staticFS, assetPath); err != nil {
			return &missingStaticFileError{Path: assetPath, Err: err}
		}
	}
	return nil
}

type missingStaticFileError struct {
	Path string
	Err  error
}

func (e *missingStaticFileError) Error() string {
	return fmt.Sprintf("required static asset not found: %s", e.Path)
}

func (e *missingStaticFileError) Unwrap() error {
	return e.Err
}

func registerStaticDir(mux *http.ServeMux, staticDir string) {
	fileServer := cacheControlForStatic(http.FileServer(http.Dir(staticDir)))
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lookupPath := staticLookupPath(r.URL.Path)
		fullPath := filepath.Join(staticDir, filepath.FromSlash(lookupPath))
		if _, err := os.Stat(fullPath); err == nil {
			fileServer.ServeHTTP(w, r)
			return
		}
		http.NotFound(w, r)
	}))
	log.Printf("serving static files from %s", staticDir)
}

func registerEmbeddedFS(mux *http.ServeMux, staticSub fs.FS) {
	fileServer := cacheControlForStatic(http.FileServer(http.FS(staticSub)))
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lookupPath := staticLookupPath(r.URL.Path)
		if _, err := staticSub.Open(lookupPath); err == nil {
			fileServer.ServeHTTP(w, r)
			return
		}
		http.NotFound(w, r)
	}))
}

// cacheControlForStatic sets a cache policy per static asset. Hashed chunk
// names are immutable; the app shell and asset manifest are never cached;
// everything else must be revalidated.
func cacheControlForStatic(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", staticCacheControl(r.URL.Path))
		next.ServeHTTP(w, r)
	})
}

func staticCacheControl(requestPath string) string {
	switch {
	case strings.HasPrefix(requestPath, "/chunks/"):
		return "public, max-age=31536000, immutable"
	case requestPath == "/" || requestPath == "/index.html" || requestPath == "/asset-manifest.json":
		return "no-store"
	default:
		return "no-cache"
	}
}

// requiresAuthentication reports whether a request path must be behind the
// session based OIDC gate. Only the HTML application document is gated;
// static assets are public and sync endpoints perform their own checks.
func requiresAuthentication(requestPath string) bool {
	switch requestPath {
	case "/", "/index.html":
		return true
	default:
		return false
	}
}

// withAccountOnDocument tells the application document who is signed in.
func withAccountOnDocument(cookieSecure bool, next http.Handler) http.Handler {
	document := httpapi.WithAccountCookie(cookieSecure, next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requiresAuthentication(r.URL.Path) {
			document.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// isDocumentRequest reports whether the request is a top-level document
// navigation, as opposed to a service worker or subresource fetch. Only real
// navigations may start the OIDC flow.
func isDocumentRequest(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	if r.Header.Get("Sec-Fetch-Mode") == "navigate" || r.Header.Get("Sec-Fetch-Dest") == "document" {
		return true
	}
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

func staticLookupPath(requestPath string) string {
	cleanPath := path.Clean("/" + strings.TrimSpace(requestPath))
	lookupPath := strings.TrimPrefix(cleanPath, "/")
	if lookupPath == "" || lookupPath == "." {
		return "index.html"
	}
	return lookupPath
}
