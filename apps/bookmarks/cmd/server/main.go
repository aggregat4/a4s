// Command server serves Bookmarks and downloads the articles to read later.
// It is released as `bmserver`.
//
// Configuration comes from the environment:
//
//	PORT                the port to listen on (default 8080)
//	BOOKMARKS_DB_PATH   the SQLite database (default data/bookmarks.db)
//	BOOKMARKS_BASE_URL  the public address, used in the feed (default
//	                    http://localhost:PORT)
//
// Signing in through the OpenID Provider:
//
//	OIDC_ISSUER_URL, OIDC_CLIENT_ID, OIDC_CLIENT_SECRET, OIDC_REDIRECT_URL
//	BOOKMARKS_SESSION_KEY    at least 32 bytes, or base64 of them; without it
//	                         sessions end when the server restarts
//	BOOKMARKS_COOKIE_SECURE  "false" to allow the session cookie over plain HTTP
//
// Tuning, which is optional:
//
//	BOOKMARKS_PAGE_SIZE                 bookmarks on a page (default 50)
//	BOOKMARKS_FEED_MONTHS               months an article stays in the feed (default 6)
//	BOOKMARKS_CRAWL_INTERVAL_SECONDS    time between downloads (default 300)
//	BOOKMARKS_CRAWL_BATCH               articles to download each time (default 20)
//	BOOKMARKS_DOWNLOAD_ATTEMPTS         tries for an article or image (default 5)
//	BOOKMARKS_DOWNLOAD_TIMEOUT_SECONDS  time for one (default 20)
//	BOOKMARKS_DOWNLOAD_MAX_BYTES        size of one (default 10485760)
//	BOOKMARKS_IMAGE_MAX_BYTES           size of an image in one (default 5242880)
//	BOOKMARKS_PDF_MAX_BYTES             size of a PDF (default 52428800)
//	BOOKMARKS_USER_AGENT                how the downloads identify themselves
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/aggregat4/a4s/apps/bookmarks/internal/crawler"
	"github.com/aggregat4/a4s/apps/bookmarks/internal/domain"
	"github.com/aggregat4/a4s/apps/bookmarks/internal/repository"
	"github.com/aggregat4/a4s/apps/bookmarks/internal/server"

	"github.com/aggregat4/a4s/pkg/auth/session"
	"github.com/aggregat4/a4s/pkg/env"
	"github.com/aggregat4/a4s/pkg/httpserver"
	"github.com/coreos/go-oidc/v3/oidc"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	port := env.GetIntFromEnv("PORT", 8080)
	config := domain.Configuration{
		MaxContentDownloadAttempts:       env.GetIntFromEnv("BOOKMARKS_DOWNLOAD_ATTEMPTS", 5),
		MaxContentDownloadTimeoutSeconds: env.GetIntFromEnv("BOOKMARKS_DOWNLOAD_TIMEOUT_SECONDS", 20),
		MaxContentDownloadSizeBytes:      env.GetIntFromEnv("BOOKMARKS_DOWNLOAD_MAX_BYTES", 10*1024*1024),
		MaxImageSizeBytes:                env.GetIntFromEnv("BOOKMARKS_IMAGE_MAX_BYTES", 5*1024*1024),
		MaxPdfSizeBytes:                  env.GetIntFromEnv("BOOKMARKS_PDF_MAX_BYTES", 50*1024*1024),
		UserAgent:                        env.GetStringFromEnv("BOOKMARKS_USER_AGENT", "Mozilla/5.0 (compatible; DeliciousBookmarks)"),
		MaxBookmarksToDownload:           env.GetIntFromEnv("BOOKMARKS_CRAWL_BATCH", 20),
		FeedCrawlingIntervalSeconds:      env.GetIntFromEnv("BOOKMARKS_CRAWL_INTERVAL_SECONDS", 5*60),
		MonthsToAddToFeed:                env.GetIntFromEnv("BOOKMARKS_FEED_MONTHS", 6),
		BookmarksPageSize:                env.GetIntFromEnv("BOOKMARKS_PAGE_SIZE", 50),
		DeliciousBookmarksBaseUrl:        strings.TrimRight(env.GetStringFromEnv("BOOKMARKS_BASE_URL", "http://localhost:"+strconv.Itoa(port)), "/"),
	}

	dbPath := env.GetStringFromEnv("BOOKMARKS_DB_PATH", filepath.Join("data", "bookmarks.db"))
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		return err
	}
	var store repository.Store
	if err := store.InitAndVerifyDb(dbPath); err != nil {
		return err
	}
	defer store.Close()

	sessions, err := session.NewManager(session.Config{
		IssuerURL:    os.Getenv("OIDC_ISSUER_URL"),
		ClientID:     os.Getenv("OIDC_CLIENT_ID"),
		ClientSecret: os.Getenv("OIDC_CLIENT_SECRET"),
		RedirectURL:  os.Getenv("OIDC_REDIRECT_URL"),
		SessionKey:   os.Getenv("BOOKMARKS_SESSION_KEY"),
		CookieSecure: os.Getenv("BOOKMARKS_COOKIE_SECURE") != "false",
		FallbackURL:  "/bookmarks",
		ResolveUser: func(_ context.Context, idToken *oidc.IDToken) (string, error) {
			return server.UserForSubject(&store, idToken.Subject)
		},
	})
	if err != nil {
		return fmt.Errorf("sign-in: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	crawlerDone := make(chan struct{})
	go func() {
		defer close(crawlerDone)
		bookmarkCrawler := crawler.Crawler{Store: &store, Config: config}
		bookmarkCrawler.Run(ctx)
	}()
	// Stop the crawler too if the server failed, and wait for it before
	// closing the database.
	defer func() {
		stop()
		<-crawlerDone
	}()

	handler := server.NewHandler(&server.Controller{Store: &store, Config: config}, sessions)
	if err := httpserver.Run(ctx, httpserver.New(":"+strconv.Itoa(port), handler)); err != nil {
		return err
	}
	log.Print("server stopped")
	return nil
}
