package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/aggregat4/a4s/apps/rssgrid/internal/config"
	"github.com/aggregat4/a4s/apps/rssgrid/internal/db"
	"github.com/aggregat4/a4s/apps/rssgrid/internal/feed"
	"github.com/aggregat4/a4s/apps/rssgrid/internal/server"
	"github.com/aggregat4/a4s/pkg/auth/session"
	"github.com/aggregat4/a4s/pkg/httpserver"
	"github.com/coreos/go-oidc/v3/oidc"
)

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))

	var configPath string
	flag.StringVar(&configPath, "config", "", "Path to configuration file (default: ~/.config/rssgrid/rssgrid.json)")
	flag.Parse()

	var cfg *config.Config
	var err error

	if configPath != "" {
		cfg, err = config.LoadWithPath(configPath)
	} else {
		cfg, err = config.Load()
	}

	if err != nil {
		fatal("Error loading configuration", err)
	}

	store, err := db.NewStore(cfg.DBPath)
	if err != nil {
		fatal("Error initializing database", err)
	}

	if err := cfg.Validate(); err != nil {
		fatal("Invalid configuration", err)
	}

	sessions, err := session.NewManager(session.Config{
		IssuerURL:    cfg.OIDC.IssuerURL,
		ClientID:     cfg.OIDC.ClientID,
		ClientSecret: cfg.OIDC.ClientSecret,
		RedirectURL:  cfg.OIDC.RedirectURL,
		SessionKey:   cfg.SessionKey,
		CookieSecure: cfg.SecureCookies,
		FallbackURL:  "/",
		ResolveUser: func(_ context.Context, idToken *oidc.IDToken) (string, error) {
			return server.UserForToken(store, idToken)
		},
	})
	if err != nil {
		fatal("Error initializing sessions", err)
	}

	srv, err := server.NewServer(store, sessions)
	if err != nil {
		fatal("Error initializing server", err)
	}

	updater := feed.NewUpdater(store, cfg.UpdateInterval, cfg.MaxPostsPerFeed)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	updater.Start(ctx)

	slog.Info("Starting server", "addr", cfg.Addr)
	serverErr := httpserver.Run(ctx, httpserver.New(cfg.Addr, srv.Handler()))
	slog.Info("Server stopped")

	// Stop the updater too if the server failed, and wait for an in-flight
	// feed update to finish before closing the store.
	stop()
	updater.Stop()
	if err := store.Close(); err != nil {
		slog.Error("Error closing database", "err", err)
	}

	if serverErr != nil {
		fatal("Error running server", serverErr)
	}
}

// fatal logs an error and exits with a non-zero status.
func fatal(msg string, err error) {
	slog.Error(msg, "err", err)
	os.Exit(1)
}
