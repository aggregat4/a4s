// Package app puts the Notes server together: the client, sign-in and the
// sync API behind one handler.
package app

import (
	"io/fs"
	"net/http"
	"strings"

	"github.com/aggregat4/a4s/apps/notes/server/internal/store"
	"github.com/aggregat4/a4s/apps/notes/server/internal/syncapi"
	"github.com/aggregat4/a4s/apps/notes/server/internal/web"
	"github.com/aggregat4/a4s/pkg/auth/session"
)

// Config is what the server is made of. Exactly one of Auth and DevUser
// says how users sign in.
type Config struct {
	Client  fs.FS
	Version string
	Store   *store.Store
	// Auth signs users in through the OpenID Provider.
	Auth *session.Manager
	// DevUser, in dev mode, is who signing in signs in as. The user of a
	// request is the dev user cookie, so tests sign in as users of their
	// own; without the cookie the request is signed out.
	DevUser string
}

// New returns the server's handler.
func New(cfg Config) (http.Handler, error) {
	mux := http.NewServeMux()
	if err := web.Register(mux, cfg.Client, cfg.Version); err != nil {
		return nil, err
	}
	syncapi.Register(mux, cfg.Store)

	var handler http.Handler
	if cfg.Auth != nil {
		// The app works without signing in (notes-spec §5.6), so only
		// opening /auth/login starts the OpenID flow; it ends back on it,
		// signed in, and goes on to the app.
		mux.Handle("GET /auth/login", cfg.Auth.LoginHandler())
		mux.Handle("GET /auth/callback", cfg.Auth.CallbackHandler())
		mux.Handle("POST /auth/logout", cfg.Auth.LogoutHandler())
		handler = cfg.Auth.WithUser(mux)
		handler = cfg.Auth.OIDCMiddleware(func(r *http.Request) bool { return !isLoginNavigation(r) })(web.Protect(handler))
	} else {
		mux.HandleFunc("GET /auth/login", func(w http.ResponseWriter, r *http.Request) {
			if _, err := r.Cookie(session.DevUserCookie); err != nil {
				http.SetCookie(w, &http.Cookie{Name: session.DevUserCookie, Value: cfg.DevUser, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode})
			}
			http.Redirect(w, r, "/", http.StatusFound)
		})
		mux.HandleFunc("POST /auth/logout", func(w http.ResponseWriter, r *http.Request) {
			http.SetCookie(w, &http.Cookie{Name: session.DevUserCookie, Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
			http.Redirect(w, r, "/", http.StatusFound)
		})
		syncapi.RegisterDev(mux, cfg.Store)
		handler = web.Protect(session.DevCookieUserMiddleware(mux))
	}
	return handler, nil
}

// isLoginNavigation reports whether a request opens the sign-in page. A
// fetch, as from the service worker, never starts the OpenID flow.
func isLoginNavigation(r *http.Request) bool {
	if r.URL.Path != "/auth/login" || r.Method != http.MethodGet {
		return false
	}
	return r.Header.Get("Sec-Fetch-Mode") == "navigate" || r.Header.Get("Sec-Fetch-Dest") == "document" ||
		strings.Contains(r.Header.Get("Accept"), "text/html")
}
