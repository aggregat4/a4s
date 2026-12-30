package crawler

import (
	"bytes"
	"context"
	"fmt"
	"github.com/aggregat4/a4s/apps/bookmarks/internal/domain"
	"github.com/aggregat4/a4s/apps/bookmarks/internal/repository"
	"log"
	"mime"
	"net/url"
	"time"

	"github.com/aggregat4/a4s/pkg/publichttp"
	"github.com/go-shiori/go-readability"
	"github.com/microcosm-cc/bluemonday"
)

type Crawler struct {
	Store  *repository.Store
	Config domain.Configuration
}

// Run crawls at every interval until the context ends. A download that this
// interrupts does not count as an attempt.
func (crawler *Crawler) Run(ctx context.Context) {
	ticker := time.NewTicker(time.Duration(crawler.Config.FeedCrawlingIntervalSeconds) * time.Second)
	defer ticker.Stop()
	log.Println("Starting bookmark crawler")
	client := publichttp.NewClient(time.Duration(crawler.Config.MaxContentDownloadTimeoutSeconds) * time.Second)
	fetcher := newFetcher(client, crawler.Config.UserAgent, requestSpacing)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			log.Println("Running bookmark crawler")
			crawler.crawl(ctx, fetcher)
		}
	}
}

// crawl does everything once. An error only ends its own step: the next run
// tries again.
func (crawler *Crawler) crawl(ctx context.Context, fetcher *fetcher) {
	if err := findNewFeedCandidates(crawler.Store); err != nil {
		log.Printf("Error finding new feed candidates: %s", err)
	}
	if err := downloadArticles(ctx, crawler.Store, fetcher, crawler.Config); err != nil {
		log.Printf("Error finding bookmarks to download: %s", err)
	}
	if err := examineArticles(crawler.Store); err != nil {
		log.Printf("Error examining articles: %s", err)
	}
	if err := downloadImages(ctx, crawler.Store, fetcher, crawler.Config); err != nil {
		log.Printf("Error finding images to download: %s", err)
	}
}

// downloadArticles downloads a batch of the articles that wait for it.
func downloadArticles(ctx context.Context, store *repository.Store, fetcher *fetcher, config domain.Configuration) error {
	waiting, err := store.GetBookmarksToDownload(config.MaxContentDownloadAttempts, config.MaxBookmarksToDownload)
	if err != nil {
		return err
	}
	for _, bookmark := range waiting {
		article, err := downloadArticle(ctx, bookmark.Url, fetcher, config)
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			log.Printf("Error downloading '%s': %s", bookmark.Url, err)
			attempts, next := nextAttempt(err, bookmark.AttemptCount, config.MaxContentDownloadAttempts, time.Now())
			err = store.MarkBookmarkAsFailedToDownload(bookmark.Id, attempts, next)
		} else {
			err = store.SaveBookmarkContent(bookmark.Id, article, article.Content, bookmark.AttemptCount+1)
		}
		if err != nil {
			log.Printf("Error saving the download of url '%s': %s", bookmark.Url, err)
		}
	}
	return nil
}

func downloadArticle(ctx context.Context, address string, fetcher *fetcher, config domain.Configuration) (domain.ReadLaterBookmarkWithContent, error) {
	log.Printf("Downloading content for url %s", address)
	page, err := fetcher.fetch(ctx, fetchRequest{address: address, accept: acceptPage, maxBytes: func(contentType string) int {
		switch {
		case domain.IsHtml(contentType):
			return config.MaxContentDownloadSizeBytes
		case isPdf(contentType):
			return config.MaxPdfSizeBytes
		}
		return 0
	}})
	if err != nil {
		return domain.ReadLaterBookmarkWithContent{}, err
	}
	result := domain.ReadLaterBookmarkWithContent{RetrievalTime: time.Now(), ContentType: page.contentType}
	if isPdf(page.contentType) {
		result.ContentType, result.Pdf = domain.PdfType, page.body
		return result, nil
	}
	if !domain.IsHtml(page.contentType) {
		// A video, for example. The reading list leads to the original.
		return result, nil
	}
	// Relative addresses count from where redirects led.
	article, err := extract(page.body, page.address)
	if err != nil {
		return domain.ReadLaterBookmarkWithContent{}, permanentError{err}
	}
	result.Title, result.Byline, result.Content = article.Title, article.Byline, article.Content
	return result, nil
}

func isPdf(contentType string) bool {
	mediaType, _, _ := mime.ParseMediaType(contentType)
	return mediaType == domain.PdfType || mediaType == "application/x-pdf"
}

var sanitisationPolicy = bluemonday.UGCPolicy()

// extract returns the readable part of a page, sanitised. The crawler runs
// inside the server, so a page that makes the parser panic must not stop it.
func extract(page []byte, address *url.URL) (article readability.Article, err error) {
	defer func() {
		if reason := recover(); reason != nil {
			err = fmt.Errorf("the parser panicked: %v", reason)
		}
	}()
	article, err = readability.FromReader(bytes.NewReader(page), address)
	if err != nil {
		return article, fmt.Errorf("parsing the page: %w", err)
	}
	article.Content = sanitisationPolicy.Sanitize(article.Content)
	return article, nil
}

func findNewFeedCandidates(store *repository.Store) error {
	log.Printf("Finding new feed candidates")
	feedCandidates, err := store.FindFeedCandidates()
	if err != nil {
		return err
	}

	for _, feedCandidate := range feedCandidates {
		err = store.SaveFeedCandidate(feedCandidate)
		if err != nil {
			// For example because the bookmark was deleted in the meantime.
			log.Printf("Error adding bookmark %d to the feed: %s", feedCandidate.BookmarkId, err)
		}
	}
	return nil
}
