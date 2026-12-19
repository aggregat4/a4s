// Command server serves one Mini Portal: its public pages and its curator
// UI. Each portal runs as its own instance, with its own database.
//
// Configuration comes from the environment:
//
//	PORT                      the port to listen on (default 8090)
//	MINIPORTALS_DB_PATH       the SQLite database (default data/portal.db)
//	MINIPORTALS_TITLE         the portal's title (required)
//	MINIPORTALS_DESCRIPTION   one line about the portal
//	MINIPORTALS_BASE_URL      the public address without a trailing slash,
//	                          for the feed (default http://localhost:PORT)
//	MINIPORTALS_THEME_DIR     a folder with the portal's theme.css; without
//	                          it the plain theme built into the binary is used
//	MINIPORTALS_CURATORS      the OIDC subjects of the curators, separated
//	                          by commas
//	MINIPORTALS_AUTH_MODE     "oidc" (default) or "dev"
//
// Signing in through the OpenID Provider (MINIPORTALS_AUTH_MODE=oidc):
//
//	OIDC_ISSUER_URL, OIDC_CLIENT_ID, OIDC_CLIENT_SECRET
//	OIDC_REDIRECT_URL          the portal's /auth/callback
//	MINIPORTALS_SESSION_KEY    at least 32 bytes, or base64 of them; without
//	                           it sessions end when the server restarts
//	MINIPORTALS_COOKIE_SECURE  "false" to allow the session cookie over
//	                           plain HTTP
//
// In dev mode the user is the a4_dev_user cookie, or MINIPORTALS_DEV_USER
// (default dev-user) without it, and that user is a curator.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/web"
	"github.com/aggregat4/a4s/pkg/auth/session"
	"github.com/aggregat4/a4s/pkg/env"
)

// Set at release time with -ldflags "-X main.version=…".
var version = "dev"

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	port := env.GetIntFromEnv("PORT", 8090)
	title := strings.TrimSpace(os.Getenv("MINIPORTALS_TITLE"))
	if title == "" {
		return errors.New("MINIPORTALS_TITLE is required")
	}

	dbPath := env.GetStringFromEnv("MINIPORTALS_DB_PATH", filepath.Join("data", "portal.db"))
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		return err
	}
	db, err := store.Open(dbPath, nil)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	cfg := web.Config{
		Store:       db,
		Version:     version,
		Title:       title,
		Description: os.Getenv("MINIPORTALS_DESCRIPTION"),
		BaseURL:     strings.TrimRight(env.GetStringFromEnv("MINIPORTALS_BASE_URL", "http://localhost:"+strconv.Itoa(port)), "/"),
		Curators:    strings.Split(os.Getenv("MINIPORTALS_CURATORS"), ","),
	}
	if dir := os.Getenv("MINIPORTALS_THEME_DIR"); dir != "" {
		cfg.Theme = os.DirFS(dir)
		log.Printf("theme from %s", dir)
	}
	switch mode := env.GetStringFromEnv("MINIPORTALS_AUTH_MODE", "oidc"); mode {
	case "dev":
		cfg.DevUser = env.GetStringFromEnv("MINIPORTALS_DEV_USER", "dev-user")
		log.Printf("dev mode: the user is the %s cookie, or %s", session.DevUserCookie, cfg.DevUser)
	case "oidc":
		cfg.Auth, err = session.NewManager(session.Config{
			IssuerURL:    os.Getenv("OIDC_ISSUER_URL"),
			ClientID:     os.Getenv("OIDC_CLIENT_ID"),
			ClientSecret: os.Getenv("OIDC_CLIENT_SECRET"),
			RedirectURL:  os.Getenv("OIDC_REDIRECT_URL"),
			SessionKey:   os.Getenv("MINIPORTALS_SESSION_KEY"),
			CookieSecure: os.Getenv("MINIPORTALS_COOKIE_SECURE") != "false",
			FallbackURL:  "/curate",
		})
		if err != nil {
			return fmt.Errorf("sign-in: %w", err)
		}
	default:
		return fmt.Errorf("MINIPORTALS_AUTH_MODE must be oidc or dev, not %q", mode)
	}

	handler, err := web.NewHandler(cfg)
	if err != nil {
		return err
	}
	server := &http.Server{
		Addr:              ":" + strconv.Itoa(port),
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	errs := make(chan error, 1)
	go func() {
		log.Printf("mini-portals %s serving %q on %s", version, title, server.Addr)
		errs <- server.ListenAndServe()
	}()
	select {
	case err := <-errs:
		return err
	case <-ctx.Done():
	}
	log.Printf("shutting down")
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdown); err != nil {
		return err
	}
	if err := <-errs; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
