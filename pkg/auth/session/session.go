// Package session signs users in through an OpenID Provider and keeps them
// signed in with an encrypted session cookie, which records the user id: the
// OIDC subject, or the application's own user when Config.ResolveUser maps
// the subject to one. A session ends when it is not used for Config.SessionTTL.
// The cookie also carries flash messages. In dev mode, DevUserMiddleware stands
// in for it.
package session

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	baseliboidc "github.com/aggregat4/a4s/pkg/auth/oidc"
	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/gorilla/sessions"
)

// CookieName is the name of the session cookie. Changing it signs everybody out.
const CookieName = "baselib-oidc-session-cookie"

type contextKey string

const (
	userIDContextKey contextKey = "session.user_id"
)

type Config struct {
	IssuerURL    string
	ClientID     string
	ClientSecret string
	RedirectURL  string
	SessionKey   string
	// SessionTTL is how long a session lasts after it was last used; 30 days
	// by default.
	SessionTTL     time.Duration
	CookieSecure   bool
	CookieSameSite http.SameSite
	CookieDomain   string
	FallbackURL    string
	// ResolveUser maps a verified ID token to the user id the session
	// records, for applications that keep users of their own. It runs once
	// per sign-in. When nil, the session records the token's subject.
	ResolveUser func(ctx context.Context, idToken *oidc.IDToken) (userID string, err error)
}

type Manager struct {
	oidcConfig    *baseliboidc.OidcConfiguration
	sessionStore  *sessions.CookieStore
	cookieOptions *sessions.Options
	fallbackURL   string
	resolveUser   func(ctx context.Context, idToken *oidc.IDToken) (string, error)
	now           func() time.Time
}

func NewManager(cfg Config) (*Manager, error) {
	if cfg.IssuerURL == "" || cfg.ClientID == "" || cfg.RedirectURL == "" {
		return nil, errors.New("oidc issuer, client id, and redirect url are required")
	}
	masterKey, err := parseSessionKey(cfg.SessionKey)
	if err != nil {
		return nil, err
	}
	hashKey, blockKey := deriveCookieKeys(masterKey)
	store := sessions.NewCookieStore(hashKey, blockKey)
	if cfg.SessionTTL == 0 {
		cfg.SessionTTL = 30 * 24 * time.Hour
	}
	if cfg.CookieSameSite == 0 {
		cfg.CookieSameSite = http.SameSiteLaxMode
	}
	options := &sessions.Options{
		Path:     "/",
		MaxAge:   int(cfg.SessionTTL.Seconds()),
		HttpOnly: true,
		Secure:   cfg.CookieSecure,
		SameSite: cfg.CookieSameSite,
		Domain:   cfg.CookieDomain,
	}
	store.Options = options
	store.MaxAge(options.MaxAge)

	provider, err := baseliboidc.CreateOidcConfiguration(cfg.IssuerURL, cfg.ClientID, cfg.ClientSecret, cfg.RedirectURL, cfg.CookieSecure)
	if err != nil {
		return nil, err
	}
	return &Manager{
		oidcConfig:    provider,
		sessionStore:  store,
		cookieOptions: options,
		fallbackURL:   cfg.FallbackURL,
		resolveUser:   cfg.ResolveUser,
		now:           time.Now,
	}, nil
}

func (m *Manager) OIDCMiddleware(skipper func(r *http.Request) bool) func(http.Handler) http.Handler {
	return m.oidcConfig.CreateOidcAuthenticationMiddleware(m.IsAuthenticated, skipper)
}

func (m *Manager) CallbackHandler() http.Handler {
	return m.oidcConfig.CreateOidcCallbackHandler(m.IsAuthenticated, m.handleIDToken, m.fallbackURL)
}

func (m *Manager) LoginHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		http.Redirect(w, r, "/", http.StatusFound)
	}
}

func (m *Manager) LogoutHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		session, err := m.sessionStore.Get(r, CookieName)
		if err == nil {
			session.Options = cloneOptions(m.cookieOptions)
			session.Options.MaxAge = -1
			_ = session.Save(r, w)
		}
		http.Redirect(w, r, "/", http.StatusFound)
	}
}

// WithUser puts the signed-in user in the request's context, and keeps the
// session of a user who keeps coming back from ending.
func (m *Manager) WithUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userID, _ := m.userIDFromSession(r)
		if userID != "" {
			if err := m.renewSession(w, r); err != nil {
				log.Printf("session not renewed: %v", err)
			}
			ctx := context.WithValue(r.Context(), userIDContextKey, userID)
			r = r.WithContext(ctx)
		}
		next.ServeHTTP(w, r)
	})
}

func (m *Manager) IsAuthenticated(r *http.Request) bool {
	userID, _ := m.userIDFromSession(r)
	return userID != ""
}

func UserIDFromContext(ctx context.Context) (string, bool) {
	value := ctx.Value(userIDContextKey)
	userID, ok := value.(string)
	if !ok || userID == "" {
		return "", false
	}
	return userID, true
}

func ContextWithUserID(ctx context.Context, userID string) context.Context {
	return context.WithValue(ctx, userIDContextKey, userID)
}

// DevUserCookie names the user of a request in dev mode. Browser tests set a
// user of their own so that they can run side by side without sharing data.
// A cookie reaches the server from pages, EventSource and the service worker.
const DevUserCookie = "a4_dev_user"

func DevUserMiddleware(userID string) func(http.Handler) http.Handler {
	if userID == "" {
		userID = "dev-user"
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requestUserID := userID
			if cookie, err := r.Cookie(DevUserCookie); err == nil && cookie.Value != "" && len(cookie.Value) <= 128 {
				requestUserID = cookie.Value
			}
			ctx := ContextWithUserID(r.Context(), requestUserID)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// DevCookieUserMiddleware takes the user of a request from the dev user
// cookie alone: without the cookie the request is signed out. Apps that
// work offline use it to test signing in and out in dev mode.
func DevCookieUserMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if cookie, err := r.Cookie(DevUserCookie); err == nil && cookie.Value != "" && len(cookie.Value) <= 128 {
			r = r.WithContext(ContextWithUserID(r.Context(), cookie.Value))
		}
		next.ServeHTTP(w, r)
	})
}

func (m *Manager) handleIDToken(w http.ResponseWriter, r *http.Request, idToken *oidc.IDToken) error {
	var claims struct {
		Subject string `json:"sub"`
	}
	if err := idToken.Claims(&claims); err != nil {
		return err
	}
	if claims.Subject == "" {
		return errors.New("id token missing sub claim")
	}
	userID := claims.Subject
	if m.resolveUser != nil {
		var err error
		userID, err = m.resolveUser(r.Context(), idToken)
		if err != nil {
			return err
		}
	}
	return m.StartSession(w, r, userID)
}

// StartSession signs the request's browser in as userID, replacing any
// session it had. The OIDC callback calls it; tests use it to sign in
// without an OpenID Provider.
func (m *Manager) StartSession(w http.ResponseWriter, r *http.Request, userID string) error {
	if userID == "" {
		return errors.New("session user id is empty")
	}
	session, err := m.sessionStore.Get(r, CookieName)
	if err != nil {
		// An undecodable cookie (for example after a session key rotation)
		// must not fail the login. gorilla returns a fresh session in that
		// case, which we populate and save to replace the invalid cookie.
		if session == nil {
			return err
		}
	}
	session.Options = cloneOptions(m.cookieOptions)
	session.Values["user_id"] = userID
	session.Values["renewed_at"] = m.now().Unix()
	return session.Save(r, w)
}

// renewSession lets the request's session last its full time again. To send few
// cookies it waits until a thirtieth of that time has passed: a day, usually.
func (m *Manager) renewSession(w http.ResponseWriter, r *http.Request) error {
	session, err := m.sessionStore.Get(r, CookieName)
	if err != nil {
		return err
	}
	// Sessions of earlier versions have no such time and are renewed at once.
	renewedAt, _ := session.Values["renewed_at"].(int64)
	if m.now().Unix()-renewedAt < int64(m.cookieOptions.MaxAge/30) {
		return nil
	}
	session.Options = cloneOptions(m.cookieOptions)
	session.Values["renewed_at"] = m.now().Unix()
	return session.Save(r, w)
}

// Flash is a message kept in the session until the next page shows it.
type Flash struct {
	Kind    string
	Message string
}

// AddFlash keeps a message of the given kind, such as "error" or "success",
// in the session for the next page to show.
func (m *Manager) AddFlash(w http.ResponseWriter, r *http.Request, kind, message string) error {
	session, err := m.sessionStore.Get(r, CookieName)
	if session == nil {
		return err
	}
	session.Options = cloneOptions(m.cookieOptions)
	session.AddFlash(message, kind)
	return session.Save(r, w)
}

// TakeFlashes returns the messages of the given kinds, in that order, and
// removes them from the session.
func (m *Manager) TakeFlashes(w http.ResponseWriter, r *http.Request, kinds ...string) ([]Flash, error) {
	session, err := m.sessionStore.Get(r, CookieName)
	if err != nil {
		return nil, err
	}
	var flashes []Flash
	for _, kind := range kinds {
		for _, value := range session.Flashes(kind) {
			if message, ok := value.(string); ok {
				flashes = append(flashes, Flash{Kind: kind, Message: message})
			}
		}
	}
	if len(flashes) == 0 {
		return nil, nil
	}
	session.Options = cloneOptions(m.cookieOptions)
	return flashes, session.Save(r, w)
}

func (m *Manager) userIDFromSession(r *http.Request) (string, bool) {
	session, err := m.sessionStore.Get(r, CookieName)
	if err != nil {
		return "", false
	}
	value, ok := session.Values["user_id"]
	if !ok {
		return "", false
	}
	userID, ok := value.(string)
	if !ok || userID == "" {
		return "", false
	}
	return userID, true
}

// parseSessionKey reads the session key as base64 when it decodes to a key
// that is long enough, and otherwise as text of at least 32 characters, so
// that a long hex or text key that happens to be valid base64 still works.
func parseSessionKey(raw string) ([]byte, error) {
	if raw == "" {
		key := make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
		return key, nil
	}
	trimmed := strings.TrimSpace(raw)
	// The environment templates are public; their key would protect nothing.
	if strings.HasPrefix(trimmed, "replace-with") {
		return nil, errors.New("session key is still the example; make one with: openssl rand -base64 32")
	}
	if decoded, err := base64.StdEncoding.DecodeString(trimmed); err == nil && len(decoded) >= 32 {
		return decoded, nil
	}
	if len(trimmed) < 32 {
		return nil, errors.New("session key must be at least 32 characters, or base64 of at least 32 bytes")
	}
	return []byte(trimmed), nil
}

func deriveCookieKeys(masterKey []byte) ([]byte, []byte) {
	hashKey := hmacSHA256(masterKey, []byte("auth"))
	blockKey := hmacSHA256(masterKey, []byte("enc"))
	return hashKey, blockKey
}

func hmacSHA256(key []byte, data []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(data)
	return mac.Sum(nil)
}

func cloneOptions(opts *sessions.Options) *sessions.Options {
	if opts == nil {
		return &sessions.Options{}
	}
	copy := *opts
	return &copy
}
