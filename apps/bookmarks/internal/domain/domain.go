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
	// Pdf is the file, if the page is one.
	Pdf []byte
}

type Configuration struct {
	MaxContentDownloadAttempts       int
	MaxContentDownloadTimeoutSeconds int
	MaxContentDownloadSizeBytes      int
	MaxImageSizeBytes                int
	MaxPdfSizeBytes                  int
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
	Finished bool
	// Failed is set once there are no more attempts to download the article.
	Failed bool
	// Attempts is how many downloads there were, and NextAttempt when the next
	// one may be.
	Attempts    int
	NextAttempt time.Time
	HasText     bool
	HasPdf      bool
	ContentType string
	// Words and Length are 0 until the crawler has examined the text. A PDF has
	// no words, and its length is 0 until it is opened.
	Words    int
	Length   int
	Position int
	Read     bool
	// Added is when the bookmark was marked as read later.
	Added time.Time
}

// IsHtml tells whether a downloaded page had text that can be shown.
func IsHtml(contentType string) bool {
	return contentType == "" || strings.Contains(contentType, "text/html") || strings.Contains(contentType, "application/xhtml+xml")
}

// PdfType is the content type of PDFs.
const PdfType = "application/pdf"

// PdfPageLength is the length of each page of a PDF. A place in one is a number
// of pages in these units, so that it can be in the middle of a page.
const PdfPageLength = 1000

// Downloads tells how far the downloads of articles are.
type Downloads struct {
	// Downloaded counts the articles that need no download any more.
	Downloaded int
	// Waiting have not been tried yet, and Retrying have failed so far.
	Waiting, Retrying, Failed []Article
}

// DownloadsOf returns the state of the downloads of these articles.
func DownloadsOf(articles []Article) (downloads Downloads) {
	for _, article := range articles {
		switch {
		case article.Failed:
			downloads.Failed = append(downloads.Failed, article)
		case article.Finished:
			downloads.Downloaded++
		case article.Attempts > 0:
			downloads.Retrying = append(downloads.Retrying, article)
		default:
			downloads.Waiting = append(downloads.Waiting, article)
		}
	}
	return downloads
}

// Complete tells whether there is nothing left to download.
func (d Downloads) Complete() bool {
	return len(d.Waiting)+len(d.Retrying)+len(d.Failed) == 0
}

// Readable tells whether the article can be read in Bookmarks.
func (a Article) Readable() bool {
	return a.HasPdf || a.HasText && IsHtml(a.ContentType)
}

// Pages is the number of pages of a PDF, or 0 until it is opened.
func (a Article) Pages() int {
	return a.Length / PdfPageLength
}

// Page is the page of a PDF with the user's place.
func (a Article) Page() int {
	return min(a.Position/PdfPageLength+1, max(1, a.Pages()))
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

// WordsLeft tells about how many words come after the user's place. The words
// are taken to be spread evenly over the text. reader.js does the same.
func (a Article) WordsLeft() int {
	if a.Length == 0 {
		return a.Words
	}
	return max(0, a.Words-a.Words*a.Position/a.Length)
}
