// Command server serves the Notes app and syncs its notes.
//
// Configuration comes from the environment:
//
//	PORT                the port to listen on (default 8080)
//	NOTES_DB_PATH       the SQLite database (default data/notes.db)
//	NOTES_STATIC_DIR    serve the client from this directory instead of the
//	                    one built into the binary, such as client/dist/app
//	NOTES_AUTH_MODE     "oidc" (default) or "dev"
//
// Signing in through the OpenID Provider (NOTES_AUTH_MODE=oidc):
//
//	OIDC_ISSUER_URL, OIDC_CLIENT_ID, OIDC_CLIENT_SECRET, OIDC_REDIRECT_URL
//	NOTES_SESSION_KEY    at least 32 bytes, or base64 of them; without it
//	                     sessions end when the server restarts
//	NOTES_COOKIE_SECURE  "false" to allow the session cookie over plain HTTP
//
// In dev mode, the user is the a4_dev_user cookie, which tests set; signing
// in sets it to NOTES_DEV_USER (default dev-user).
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
	"syscall"
	"time"

	"github.com/aggregat4/a4s/apps/notes/server/internal/app"
	"github.com/aggregat4/a4s/apps/notes/server/internal/store"
	"github.com/aggregat4/a4s/apps/notes/server/internal/web"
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
	port := env.GetIntFromEnv("PORT", 8080)
	client := web.Embedded()
	if dir := os.Getenv("NOTES_STATIC_DIR"); dir != "" {
		client = os.DirFS(dir)
		log.Printf("serving the client from %s", dir)
	}

	dbPath := env.GetStringFromEnv("NOTES_DB_PATH", filepath.Join("data", "notes.db"))
	if dbPath != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
			return err
		}
	}
	db, err := store.Open(dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	cfg := app.Config{Client: client, Version: version, Store: db}
	switch mode := env.GetStringFromEnv("NOTES_AUTH_MODE", "oidc"); mode {
	case "dev":
		cfg.DevUser = env.GetStringFromEnv("NOTES_DEV_USER", "dev-user")
		log.Printf("dev mode: the user is the %s cookie", session.DevUserCookie)
	case "oidc":
		cfg.Auth, err = session.NewManager(session.Config{
			IssuerURL:    os.Getenv("OIDC_ISSUER_URL"),
			ClientID:     os.Getenv("OIDC_CLIENT_ID"),
			ClientSecret: os.Getenv("OIDC_CLIENT_SECRET"),
			RedirectURL:  os.Getenv("OIDC_REDIRECT_URL"),
			SessionKey:   os.Getenv("NOTES_SESSION_KEY"),
			CookieSecure: os.Getenv("NOTES_COOKIE_SECURE") != "false",
			FallbackURL:  "/",
		})
		if err != nil {
			return fmt.Errorf("sign-in: %w", err)
		}
	default:
		return fmt.Errorf(`NOTES_AUTH_MODE must be "oidc" or "dev", not %q`, mode)
	}
	return serve(port, cfg)
}

func serve(port int, cfg app.Config) error {
	handler, err := app.New(cfg)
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
		log.Printf("notes %s listening on %s", version, server.Addr)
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
