package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"

	"github.com/aggregat4/a4s/apps/bookmarks/internal/crawler"
	"github.com/aggregat4/a4s/apps/bookmarks/internal/domain"
	"github.com/aggregat4/a4s/apps/bookmarks/internal/repository"
	"github.com/aggregat4/a4s/apps/bookmarks/internal/server"

	"github.com/aggregat4/a4s/pkg/auth/session"
	"github.com/aggregat4/a4s/pkg/env"
	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/joho/godotenv"
	_ "github.com/mattn/go-sqlite3"
)

func main() {
	err := godotenv.Load()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		panic(fmt.Errorf("error loading .env file: %s", err))
	}
	var dbFilename = env.RequireStringFromEnv("DELBM_DB_FILENAME")
	var store repository.Store
	err = store.InitAndVerifyDb(dbFilename)
	if err != nil {
		panic(err)
	}
	defer store.Close()
	// Without a configured key, the server makes up one, which logs everyone
	// out on every restart.
	redirectURL := env.RequireStringFromEnv("DELBM_OIDC_REDIRECT_URI")
	parsedRedirectURL, err := url.Parse(redirectURL)
	if err != nil {
		panic(fmt.Errorf("invalid DELBM_OIDC_REDIRECT_URI: %w", err))
	}
	sessions, err := session.NewManager(session.Config{
		IssuerURL:    env.RequireStringFromEnv("DELBM_OIDC_IDP_SERVER"),
		ClientID:     env.RequireStringFromEnv("DELBM_OIDC_CLIENT_ID"),
		ClientSecret: env.RequireStringFromEnv("DELBM_OIDC_CLIENT_SECRET"),
		RedirectURL:  redirectURL,
		SessionKey:   env.GetStringFromEnv("DELBM_SESSION_COOKIE_SECRET_KEY", ""),
		// The login cookie is only sent over HTTPS when the server is
		// reached over HTTPS, as its OIDC callback is.
		CookieSecure: parsedRedirectURL.Scheme == "https",
		FallbackURL:  "/bookmarks",
		ResolveUser: func(_ context.Context, idToken *oidc.IDToken) (string, error) {
			return server.UserForSubject(&store, idToken.Subject)
		},
	})
	if err != nil {
		panic(fmt.Errorf("session config error: %w", err))
	}
	// Get and init config
	config := domain.Configuration{
		MaxContentDownloadAttempts:       env.GetIntFromEnv("DELBM_MAX_CONTENT_DOWNLOAD_ATTEMPTS", 3),
		MaxContentDownloadTimeoutSeconds: env.GetIntFromEnv("DELBM_MAX_CONTENT_DOWNLOAD_TIMEOUT_SECONDS", 20),
		MaxContentDownloadSizeBytes:      env.GetIntFromEnv("DELBM_MAX_CONTENT_DOWNLOAD_SIZE_BYTES", 2*1024*1024),
		MaxBookmarksToDownload:           env.GetIntFromEnv("DELBM_MAX_BOOKMARKS_TO_DOWNLOAD", 20),
		FeedCrawlingIntervalSeconds:      env.GetIntFromEnv("DELBM_FEED_CRAWLING_INTERVAL_SECONDS", 5*60),
		MonthsToAddToFeed:                env.GetIntFromEnv("DELBM_MONTHS_TO_ADD_TO_FEED", 6),
		BookmarksPageSize:                env.GetIntFromEnv("DELBM_PAGE_SIZE", 50),
		DeliciousBookmarksBaseUrl:        env.RequireStringFromEnv("DELBM_BASE_URL"),
		ServerReadTimeoutSeconds:         env.GetIntFromEnv("DELBM_SERVER_READ_TIMEOUT_SECONDS", 5),
		ServerWriteTimeoutSeconds:        env.GetIntFromEnv("DELBM_SERVER_WRITE_TIMEOUT_SECONDS", 10),
		ServerPort:                       env.GetIntFromEnv("DELBM_SERVER_PORT", 1323),
	}
	// Start the bookMarkCrawler
	quitChannel := make(chan struct{})
	bookMarkCrawler := crawler.Crawler{
		Store:  &store,
		Config: config,
	}
	bookMarkCrawler.Run(quitChannel)
	// Start the server
	server.RunServer(server.Controller{
		Store:  &store,
		Config: config,
	}, sessions)
}
