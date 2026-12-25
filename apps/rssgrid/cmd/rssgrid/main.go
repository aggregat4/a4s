// Command rssgrid serves RSSGrid and updates its feeds.
//
// Configuration comes from the environment:
//
//	PORT                        the port to listen on (default 8080)
//	RSSGRID_DB_PATH             the SQLite database (default data/rssgrid.db)
//	RSSGRID_UPDATE_INTERVAL     time between feed updates (default 30m)
//	RSSGRID_MAX_POSTS_PER_FEED  posts to keep per feed; older ones are
//	                            deleted (default 100)
//
// Signing in through the OpenID Provider:
//
//	OIDC_ISSUER_URL, OIDC_CLIENT_ID, OIDC_CLIENT_SECRET, OIDC_REDIRECT_URL
//	RSSGRID_SESSION_KEY    at least 32 bytes, or base64 of them; without it
//	                       sessions end when the server restarts
//	RSSGRID_COOKIE_SECURE  "false" to allow the session cookie over plain HTTP
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/aggregat4/a4s/apps/rssgrid/internal/db"
	"github.com/aggregat4/a4s/apps/rssgrid/internal/feed"
	"github.com/aggregat4/a4s/apps/rssgrid/internal/server"
	"github.com/aggregat4/a4s/pkg/auth/session"
	"github.com/aggregat4/a4s/pkg/env"
	"github.com/aggregat4/a4s/pkg/httpserver"
	"github.com/coreos/go-oidc/v3/oidc"
)

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	if err := run(); err != nil {
		slog.Error("RSSGrid failed", "err", err)
		os.Exit(1)
	}
}

func run() error {
	port := env.GetIntFromEnv("PORT", 8080)
	updateInterval, err := time.ParseDuration(env.GetStringFromEnv("RSSGRID_UPDATE_INTERVAL", "30m"))
	if err != nil || updateInterval <= 0 {
		return fmt.Errorf("RSSGRID_UPDATE_INTERVAL must be a time such as 30m, not %q", os.Getenv("RSSGRID_UPDATE_INTERVAL"))
	}
	maxPostsPerFeed := env.GetIntFromEnv("RSSGRID_MAX_POSTS_PER_FEED", 100)

	dbPath := env.GetStringFromEnv("RSSGRID_DB_PATH", filepath.Join("data", "rssgrid.db"))
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		return err
	}
	store, err := db.NewStore(dbPath)
	if err != nil {
		return err
	}
	defer func() {
		if err := store.Close(); err != nil {
			slog.Error("Error closing database", "err", err)
		}
	}()

	sessions, err := session.NewManager(session.Config{
		IssuerURL:    os.Getenv("OIDC_ISSUER_URL"),
		ClientID:     os.Getenv("OIDC_CLIENT_ID"),
		ClientSecret: os.Getenv("OIDC_CLIENT_SECRET"),
		RedirectURL:  os.Getenv("OIDC_REDIRECT_URL"),
		SessionKey:   os.Getenv("RSSGRID_SESSION_KEY"),
		CookieSecure: os.Getenv("RSSGRID_COOKIE_SECURE") != "false",
		FallbackURL:  "/",
		ResolveUser: func(_ context.Context, idToken *oidc.IDToken) (string, error) {
			return server.UserForToken(store, idToken)
		},
	})
	if err != nil {
		return fmt.Errorf("sign-in: %w", err)
	}
	srv, err := server.NewServer(store, sessions)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	updater := feed.NewUpdater(store, updateInterval, maxPostsPerFeed)
	updater.Start(ctx)
	// Stop the updater too if the server failed, and wait for an update that
	// is running before closing the database.
	defer func() {
		stop()
		updater.Stop()
	}()

	if err := httpserver.Run(ctx, httpserver.New(":"+strconv.Itoa(port), srv.Handler())); err != nil {
		return err
	}
	slog.Info("Server stopped")
	return nil
}
