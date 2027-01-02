// Command server serves one Mini Portal: its public pages and its curator
// UI. Each portal runs as its own instance, with its own database.
//
// What the portal is about, its theme, and the model and budget that
// draft its proposals are in the portal's JSON file (see
// internal/config, and deploy/config/mini-portals-ando for the Ando
// portal). Deployment
// comes from the environment:
//
//	PORT                      the port to listen on (default 8090)
//	MINIPORTALS_CONFIG        the portal's JSON file (required)
//	MINIPORTALS_DB_PATH       the SQLite database (default data/portal.db)
//	MINIPORTALS_BASE_URL      the public address without a trailing slash,
//	                          for the feed (default http://localhost:PORT)
//	MINIPORTALS_CURATORS      the OIDC subjects of the curators, separated
//	                          by commas
//	MINIPORTALS_MODEL_API_KEY the key for the portal's model API; needed
//	                          when the portal file names a model
//	MINIPORTALS_SEARCH_API_KEY the key for the portal's search provider;
//	                          needed when the portal file has search
//	                          settings
//	MINIPORTALS_OPENVERSE_CLIENT_ID, MINIPORTALS_OPENVERSE_CLIENT_SECRET
//	                          the portal's registration with Openverse;
//	                          needed when the portal file has Openverse
//	                          settings
//	MINIPORTALS_CLIENT_DIR    serve the map client from this directory instead
//	                          of the one in the binary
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
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/config"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/draft"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/fetch"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/imageimport"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/linkcheck"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/monitor"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/openverse"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/places"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/research"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/search"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/seed"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/submit"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/web"
	"github.com/aggregat4/a4s/pkg/auth/session"
	"github.com/aggregat4/a4s/pkg/env"
	"github.com/aggregat4/a4s/pkg/httpserver"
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
	configPath := os.Getenv("MINIPORTALS_CONFIG")
	if configPath == "" {
		return errors.New("MINIPORTALS_CONFIG is required")
	}
	portal, err := config.Load(configPath)
	if err != nil {
		return err
	}

	baseURL := strings.TrimRight(env.GetStringFromEnv("MINIPORTALS_BASE_URL", "http://localhost:"+strconv.Itoa(port)), "/")
	if portal.Fetch.UserAgent == "" {
		portal.Fetch.UserAgent = config.DefaultUserAgent(baseURL)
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

	wake := make(chan struct{}, 1)
	worker := &submit.Worker{
		Store: db,
		Fetcher: fetch.New(fetch.Options{
			UserAgent:    portal.Fetch.UserAgent,
			MaxBytes:     portal.Fetch.MaxBytes,
			Timeout:      time.Duration(portal.Fetch.TimeoutSeconds) * time.Second,
			HostInterval: time.Duration(portal.Fetch.HostIntervalSeconds) * time.Second,
		}),
		Wake: wake,
	}
	var pictures imageimport.PictureSearcher
	if settings := portal.Images.Openverse; settings != nil {
		pictures, err = openverse.New(openverse.Options{
			Endpoint:     settings.Endpoint,
			ClientID:     os.Getenv("MINIPORTALS_OPENVERSE_CLIENT_ID"),
			ClientSecret: os.Getenv("MINIPORTALS_OPENVERSE_CLIENT_SECRET"),
			UserAgent:    portal.Fetch.UserAgent,
			// Openverse allows 100 requests a minute.
			Interval: time.Second,
		})
		if err != nil {
			return fmt.Errorf("%w (set MINIPORTALS_OPENVERSE_CLIENT_ID and MINIPORTALS_OPENVERSE_CLIENT_SECRET)", err)
		}
		log.Printf("searching Openverse for pictures")
	}
	worker.Images = imageimport.New(db, worker.Fetcher, portal.Images, pictures)
	worker.Links = linkcheck.New(db, worker.Fetcher, portal.Links)
	worker.LinksPerRun = portal.Links.PerRun
	cfg := web.Config{
		Store:       db,
		Version:     version,
		Title:       portal.Title,
		Description: portal.Description,
		BaseURL:     baseURL,
		Curators:    strings.Split(os.Getenv("MINIPORTALS_CURATORS"), ","),
		Wake:        wake,
		Currency:    portal.Budget.Currency,
		ImageLimits: imageimport.Limits(portal.Images),
		OpenImages:  portal.Images.Openverse != nil,
		Map:         portal.Map,
		Lookup:      portal.Lookup,
		Client:      web.EmbeddedClient(),
	}
	if dir := os.Getenv("MINIPORTALS_CLIENT_DIR"); dir != "" {
		cfg.Client = os.DirFS(dir)
	}
	if portal.Theme != "" {
		cfg.Theme = os.DirFS(portal.Theme)
		log.Printf("theme from %s", portal.Theme)
	}
	if portal.Map != nil && portal.Map.Places != "" {
		cfg.Places = places.New(portal.Map.Places, portal.Fetch.UserAgent)
	}
	if portal.Seed != nil {
		worker.Seeder = seed.New(portal.Seed.Wikidata, portal.Fetch.UserAgent)
		cfg.Seeding = true
		if portal.Seed.Commons != nil {
			worker.Commons = seed.NewCommons(worker.Seeder, worker.Fetcher, portal.Images.CommonsAPI, portal.Seed.Commons.Category)
			cfg.CommonsCategory = portal.Seed.Commons.Category
		}
	}
	if portal.Model != nil {
		worker.Drafter, err = draft.New(portal, os.Getenv("MINIPORTALS_MODEL_API_KEY"), db)
		if err != nil {
			return fmt.Errorf("%w (set MINIPORTALS_MODEL_API_KEY)", err)
		}
		cfg.Drafting = true
		cfg.MonthlyBudget = int64(math.Round(portal.Budget.Monthly * 1e6))
		log.Printf("drafting with %s, at most %s a month", portal.Model.Name, draft.FormatMoney(cfg.MonthlyBudget, cfg.Currency))
		worker.Researcher = research.New(db, worker.Fetcher, worker.Drafter, portal.Scope)
		cfg.Researching = true
		cfg.Describing = portal.Model.ReadsImages
		cfg.ResearchCost = worker.Researcher.MaxCost()
		cfg.PostCost = worker.Researcher.MaxPostCost()
		cfg.AnnotationCost = worker.Researcher.MaxAnnotationCost()
		cfg.CurationBudget = int64(math.Round(portal.Budget.Curation * 1e6))
	}
	var searcher search.Searcher
	if portal.Search != nil {
		brave, err := search.NewBrave(portal, os.Getenv("MINIPORTALS_SEARCH_API_KEY"), db)
		if err != nil {
			return fmt.Errorf("%w (set MINIPORTALS_SEARCH_API_KEY)", err)
		}
		searcher = brave
		cfg.Finding = portal.Finding != nil
		cfg.SkipSites = portal.Search.SkipSites
		log.Printf("searching with %s", portal.Search.Provider)
	}
	if portal.Monitoring != nil || portal.Finding != nil {
		worker.Monitor = monitor.New(db, worker.Fetcher, searcher, portal)
	}
	if portal.Monitoring != nil {
		worker.MonitorEvery = time.Duration(portal.Monitoring.EveryHours) * time.Hour
		cfg.Monitoring = portal.Monitoring
		log.Printf("monitoring every %d hours", portal.Monitoring.EveryHours)
	}
	cfg.MonitoringBudget = int64(math.Round(portal.Budget.Monitoring * 1e6))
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
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- worker.Run(workerCtx) }()
	defer func() {
		stopWorker()
		if err := <-workerDone; err != nil {
			log.Printf("submissions: %v", err)
		}
	}()
	log.Printf("mini-portals %s serving %q", version, portal.Title)
	if err := httpserver.Run(ctx, httpserver.New(":"+strconv.Itoa(port), handler)); err != nil {
		return err
	}
	log.Printf("server stopped")
	return nil
}
