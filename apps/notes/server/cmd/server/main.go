// Command server serves the Notes app and syncs its notes. Released as
// `notes`, it also runs the operator's commands (notes-spec §13):
//
//	notes [serve]            serve the app
//	notes backup DIR         write a consistent copy of the database and
//	                         every user's notes as Markdown into DIR
//	notes new-generations    after restoring the database from a backup,
//	                         give every user a new server generation, so
//	                         their devices send back what the backup lacks,
//	                         and revoke every share token
//
// The commands other than serve need the database to exist.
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
	"maps"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"syscall"
	"time"

	"github.com/aggregat4/a4s/apps/notes/server/internal/app"
	"github.com/aggregat4/a4s/apps/notes/server/internal/backup"
	"github.com/aggregat4/a4s/apps/notes/server/internal/store"
	"github.com/aggregat4/a4s/apps/notes/server/internal/web"
	"github.com/aggregat4/a4s/pkg/auth/session"
	"github.com/aggregat4/a4s/pkg/env"
)

// Set at release time with -ldflags "-X main.version=…".
var version = "dev"

func main() {
	if err := run(os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}

const usage = "usage: notes [serve] | notes backup DIR | notes new-generations"

func run(args []string) error {
	command := "serve"
	if len(args) > 0 {
		command, args = args[0], args[1:]
	}
	switch {
	case command == "serve" && len(args) == 0:
		return runServer()
	case command == "backup" && len(args) == 1:
		db, err := openStore(false)
		if err != nil {
			return err
		}
		defer func() { _ = db.Close() }()
		report, err := backup.Run(context.Background(), db, args[0])
		if err != nil {
			return fmt.Errorf("backup: %w", err)
		}
		for _, subject := range slices.Sorted(maps.Keys(report.Missing)) {
			for _, m := range report.Missing[subject] {
				log.Printf("backup: %s's note %s refers to %s, which the server does not have", subject, m.Note, m.Path)
			}
		}
		log.Printf("backed up into %s", args[0])
		return nil
	case command == "new-generations" && len(args) == 0:
		db, err := openStore(false)
		if err != nil {
			return err
		}
		defer func() { _ = db.Close() }()
		n, err := db.NewGenerations(context.Background())
		if err != nil {
			return fmt.Errorf("new generations: %w", err)
		}
		log.Printf("gave %d users a new generation and revoked every share token", n)
		return nil
	default:
		return errors.New(usage)
	}
}

// openStore opens the database at NOTES_DB_PATH. Only the server creates
// it: a command given the wrong path must not make an empty database.
func openStore(create bool) (*store.Store, error) {
	dbPath := env.GetStringFromEnv("NOTES_DB_PATH", filepath.Join("data", "notes.db"))
	if dbPath != ":memory:" {
		if create {
			if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
				return nil, err
			}
		} else if _, err := os.Stat(dbPath); err != nil {
			return nil, fmt.Errorf("database: %w", err)
		}
	}
	return store.Open(dbPath)
}

func runServer() error {
	port := env.GetIntFromEnv("PORT", 8080)
	client := web.Embedded()
	if dir := os.Getenv("NOTES_STATIC_DIR"); dir != "" {
		client = os.DirFS(dir)
		log.Printf("serving the client from %s", dir)
	}
	db, err := openStore(true)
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
