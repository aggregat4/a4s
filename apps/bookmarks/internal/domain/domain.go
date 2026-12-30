package domain

import (
	"net/url"
	"strings"
	"time"
)

type BookmarkSlice struct {
	Bookmarks   []Bookmark
	HasLeft     bool
	LeftOffset  int64
	HasRight    bool
	RightOffset int64
	SearchQuery string
	RssFeedUrl  string
}

type Bookmark struct {
	URL         string
	Title       string
	Description string
	Tags        string
	Private     bool
	Readlater   bool
	Created     time.Time
	Updated     time.Time
	// ArticleId is the article that can be read for the bookmark, or 0.
	ArticleId int64
}

type ReadLaterBookmarkWithContent struct {
	Url                   string
	SuccessfullyRetrieved bool
	Title                 string
	Byline                string
	Content               string
	RetrievalTime         time.Time
	ContentType           string
}

type Configuration struct {
	MaxContentDownloadAttempts       int
	MaxContentDownloadTimeoutSeconds int
	MaxContentDownloadSizeBytes      int
	MaxImageSizeBytes                int
	UserAgent                        string
	MaxBookmarksToDownload           int
	FeedCrawlingIntervalSeconds      int
	MonthsToAddToFeed                int
	BookmarksPageSize                int
	DeliciousBookmarksBaseUrl        string
}

const (
	DirectionLeft  int = 0
	DirectionRight int = 1
)

type ReadLaterBookmark struct {
	Id           uint64
	Url          string
	AttemptCount int
}

type FeedCandidate struct {
	BookmarkId int
	UserId     int
}

// WaitingImage is an image of an article that has no stored copy yet.
type WaitingImage struct {
	Id         int64
	Url        string
	ArticleUrl string
	Attempts   int
}

// StoredImage is the copy of an image. Width and Height are 0 if unknown.
type StoredImage struct {
	ContentType   string
	Width, Height int
	Data          []byte
}

// Article is a bookmark that was marked as read later.
type Article struct {
	Id     int64
	Url    string
	Title  string
	Byline string
	// Finished is set once the article is downloaded, or cannot be.
	Finished    bool
	HasText     bool
	ContentType string
	// Words and Length are 0 until the crawler has examined the text.
	Words    int
	Length   int
	Position int
	Read     bool
}

// IsHtml tells whether a downloaded page had text that can be shown.
func IsHtml(contentType string) bool {
	return contentType == "" || strings.Contains(contentType, "text/html") || strings.Contains(contentType, "application/xhtml+xml")
}

// Readable tells whether the article can be read in Bookmarks.
func (a Article) Readable() bool {
	return a.HasText && IsHtml(a.ContentType)
}

// Site is the name of the site that the article is from.
func (a Article) Site() string {
	address, err := url.Parse(a.Url)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(address.Hostname(), "www.")
}

// Percent tells how much of the text comes before the user's place.
func (a Article) Percent() int {
	if a.Length == 0 {
		return 0
	}
	return min(100*a.Position/a.Length, 100)
}

// Minutes estimates how long the whole article takes to read, or 0.
func (a Article) Minutes() int {
	const wordsPerMinute = 230
	return (a.Words + wordsPerMinute - 1) / wordsPerMinute
}

// MinutesLeft estimates how long the rest of the article takes to read.
func (a Article) MinutesLeft() int {
	return (a.Minutes()*(100-a.Percent()) + 99) / 100
}
