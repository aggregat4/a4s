package crawler

import (
	"context"
	"fmt"
	"github.com/aggregat4/a4s/apps/bookmarks/internal/domain"
	"github.com/aggregat4/a4s/apps/bookmarks/internal/repository"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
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
	downloadHttpClient := publichttp.NewClient(time.Duration(crawler.Config.MaxContentDownloadTimeoutSeconds) * time.Second)
	sanitisationPolicy := bluemonday.UGCPolicy()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			log.Println("Running bookmark crawler")
			// An error only ends its own step: the next run tries again.
			if err := findNewFeedCandidates(crawler.Store, crawler.Config.MonthsToAddToFeed); err != nil {
				log.Printf("Error finding new feed candidates: %s", err)
			}
			if err := pruneFeedCandidates(crawler.Store, crawler.Config.MonthsToAddToFeed); err != nil {
				log.Printf("Error pruning feed candidates: %s", err)
			}
			if err := downloadNewReadLaterItems(ctx, crawler.Store, downloadHttpClient, sanitisationPolicy, crawler.Config); err != nil {
				log.Printf("Error finding bookmarks to download: %s", err)
			}
		}
	}
}

func pruneFeedCandidates(store *repository.Store, monthsToAddToFeed int) error {
	log.Println("Pruning feed candidates")
	return store.PruneFeedCandidates(calculateFeedCutoffDate(monthsToAddToFeed))
}

// Download all the bookmarks that are not downladed yet and where retrieval_attempt_count is
// not more than our threshold. We also limit the amount of bookmarks we attempt to download so
// that we download in smaller batches and not overwhelm the system
func downloadNewReadLaterItems(ctx context.Context, store *repository.Store, client *http.Client, sanitisationPolicy *bluemonday.Policy, config domain.Configuration) error {
	bookmarksToDownload, err := store.GetBookmarksToDownload(config.MaxContentDownloadAttempts, config.MaxBookmarksToDownload)
	if err != nil {
		return err
	}

	for _, bookmark := range bookmarksToDownload {
		downloadedUrl, err := downloadContent(ctx, bookmark.Url, client, config.MaxContentDownloadSizeBytes)
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			// TODO: figure out what go logging semantics are since I need this info to debug
			log.Printf("Error downloading content for url '%s' and marking it as failed to download: %s", bookmark.Url, err)
			err = store.MarkBookmarkAsFailedToDownload(bookmark.Id, bookmark.AttemptCount+1)
		} else {
			// Sanitise the content with bluemonday just to be sure and to perhaps have some saner content
			sanitised := sanitisationPolicy.Sanitize(downloadedUrl.Content)
			// log.Println(sanitised)
			err = store.SaveBookmarkContent(bookmark.Id, downloadedUrl, sanitised, bookmark.AttemptCount+1)
		}
		if err != nil {
			log.Printf("Error saving the download of url '%s': %s", bookmark.Url, err)
		}
	}
	return nil
}

func downloadContent(ctx context.Context, urlString string, client *http.Client, maxContentDownloadSizeBytes int) (domain.ReadLaterBookmarkWithContent, error) {
	log.Printf("Downloading content for url %s", urlString)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, urlString, nil)
	if err != nil {
		return domain.ReadLaterBookmarkWithContent{}, err
	}

	resp, err := client.Do(req)
	if err != nil {
		return domain.ReadLaterBookmarkWithContent{}, err
	}
	defer resp.Body.Close()

	contentType := resp.Header.Get("Content-Type")

	limitReader := io.LimitReader(resp.Body, int64(maxContentDownloadSizeBytes))
	bodyBytes, err := io.ReadAll(limitReader)
	if err != nil {
		return domain.ReadLaterBookmarkWithContent{}, fmt.Errorf("error reading response body from %s: %w", urlString, err)
	}

	content := string(bodyBytes)

	realUrl, err := url.Parse(urlString)
	if err == nil {
		article, err := readability.FromReader(strings.NewReader(content), realUrl)
		if err != nil {
			return domain.ReadLaterBookmarkWithContent{}, fmt.Errorf("error parsing content from %s: %w", urlString, err)
		} else {
			// log.Println(article.Content)
			// log.Println(article.TextContent)
			return domain.ReadLaterBookmarkWithContent{
				RetrievalTime: time.Now(),
				Title:         article.Title,
				Byline:        article.Byline,
				Content:       article.Content,
				ContentType:   contentType}, nil
		}
	} else {
		return domain.ReadLaterBookmarkWithContent{}, err
	}
}

func findNewFeedCandidates(store *repository.Store, defaultMonthsToAddToFeed int) error {
	log.Printf("Finding new feed candidates")
	feed_cutoff_date := calculateFeedCutoffDate(defaultMonthsToAddToFeed)
	feedCandidates, err := store.FindFeedCandidates(feed_cutoff_date)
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

func calculateFeedCutoffDate(monthsToAddToFeed int) int64 {
	return time.Now().AddDate(0, -monthsToAddToFeed, 0).Unix()
}
