// Package imageimport proposes images for an entry from an address: a
// category, file page or file on Wikimedia Commons, an image file, or a web page whose
// pictures are taken. Pictures from Commons bring their licence and author;
// the others are proposed with an unknown licence and stay private until a
// curator publishes them. It also searches Openverse for openly licensed
// pictures of an entry.
package imageimport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/commons"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/config"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/fetch"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/imaging"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
)

// Importer proposes images. Its zero value is not usable; use New.
type Importer struct {
	store    *store.Store
	fetcher  *fetch.Fetcher
	settings config.Images
	pictures PictureSearcher
}

// New returns an Importer. Every request, Commons' API included, goes
// through fetcher, so that it waits its turn at its site. pictures searches
// for openly licensed pictures; nil when the portal does not.
func New(db *store.Store, fetcher *fetch.Fetcher, settings config.Images, pictures PictureSearcher) *Importer {
	return &Importer{store: db, fetcher: fetcher, settings: settings, pictures: pictures}
}

// Limits are the limits a portal's image settings set on each image.
func Limits(settings config.Images) imaging.Limits {
	return imaging.Limits{
		MaxBytes:  settings.MaxBytes,
		MaxPixels: imaging.DefaultLimits.MaxPixels,
		MaxSide:   settings.MaxSide,
		SmallSide: settings.SmallSide,
		ThumbSide: imaging.DefaultLimits.ThumbSide,
	}
}

// Result says what an import did.
type Result struct {
	source   string // of the images, such as store.ImportAddress
	Proposed int
	// Skipped lists why pictures were left out, one reason each.
	Skipped []string
	// failure is the first error of a picture that could not be read.
	failure string
}

// failed records a picture that could not be read, and why.
func (r *Result) failed(reason string, err error) {
	r.Skipped = append(r.Skipped, reason)
	if r.failure == "" {
		r.failure = err.Error()
	}
}

// Note sums up the skipped pictures for the curator.
func (r Result) Note() string {
	if len(r.Skipped) == 0 {
		return ""
	}
	counts := map[string]int{}
	var order []string
	for _, reason := range r.Skipped {
		if counts[reason] == 0 {
			order = append(order, reason)
		}
		counts[reason]++
	}
	parts := make([]string, len(order))
	for i, reason := range order {
		parts[i] = fmt.Sprintf("%d %s", counts[reason], reason)
	}
	note := "Left out: " + strings.Join(parts, "; ") + "."
	if r.failure != "" {
		note += " The first that could not be read: " + r.failure + "."
	}
	return note
}

// Reasons for leaving a picture out.
const (
	skipKnown    = "rejected or already there"
	skipSmall    = "too small"
	skipFailed   = "could not be read"
	skipBudget   = "over the download limit"
	skipTooMany  = "beyond the number taken from one address"
	skipNotImage = "not an image"
)

// Import proposes the images at rawURL for an entry.
func (im *Importer) Import(ctx context.Context, entryID int64, rawURL string) (Result, error) {
	result := Result{source: store.ImportAddress}
	budget := im.settings.MaxBytesPerSource
	if name, ok := commons.CategoryName(rawURL); ok {
		result.source = store.ImportCommons
		err := im.importCategory(ctx, entryID, name, budget, &result)
		return result, err
	}
	if name, ok := commonsFile(rawURL); ok {
		err := im.importCommons(ctx, entryID, name, &budget, &result)
		return result, err
	}
	file, err := im.fetcher.FetchFile(ctx, rawURL, "image/*,text/html;q=0.9,application/xhtml+xml;q=0.9",
		min(im.settings.MaxBytes, budget))
	if err != nil {
		return result, err
	}
	switch file.MediaType {
	case "text/html", "application/xhtml+xml":
		return result, im.importPage(ctx, entryID, rawURL, file, budget, &result)
	}
	if known, err := im.store.KnownImageFile(ctx, entryID, rawURL); err != nil || known {
		if known {
			result.Skipped = append(result.Skipped, skipKnown)
		}
		return result, err
	}
	processed, err := imaging.Process(file.Data, Limits(im.settings))
	if err != nil {
		return result, err
	}
	if im.tooSmall(processed) {
		return result, errors.New("the image is too small to show")
	}
	host := hostOf(file.FinalURL)
	err = im.propose(ctx, entryID, rawURL, store.ImageInput{
		Alt: "", Credit: host, Licence: store.LicenceUnknown, SourceURL: rawURL,
	}, processed, &result)
	return result, err
}

// importPage proposes a page's pictures, best first, within the limits.
func (im *Importer) importPage(ctx context.Context, entryID int64, pageURL string, page fetch.File, budget int64, result *Result) error {
	budget -= int64(len(page.Data))
	title, candidates, err := fetch.PageImages(page)
	if err != nil {
		return err
	}
	if len(candidates) == 0 {
		return errors.New("the page has no pictures")
	}
	credit := hostOf(page.FinalURL)
	if title != "" {
		credit = title + " (" + credit + ")"
	}
	for _, candidate := range candidates {
		if result.Proposed >= im.settings.PerSource {
			result.Skipped = append(result.Skipped, skipTooMany)
			continue
		}
		if budget <= 0 {
			result.Skipped = append(result.Skipped, skipBudget)
			continue
		}
		if name, ok := commonsFile(candidate); ok {
			if err := im.importCommons(ctx, entryID, name, &budget, result); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				result.failed(skipFailed, err)
			}
			continue
		}
		known, err := im.store.KnownImageFile(ctx, entryID, candidate)
		if err != nil {
			return err
		}
		if known {
			result.Skipped = append(result.Skipped, skipKnown)
			continue
		}
		file, err := im.fetcher.FetchFile(ctx, candidate, "image/*", min(im.settings.MaxBytes, budget))
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if errors.Is(err, fetch.ErrTooLarge) && budget < im.settings.MaxBytes {
				result.Skipped = append(result.Skipped, skipBudget)
			} else {
				result.failed(skipFailed, err)
			}
			continue
		}
		budget -= int64(len(file.Data))
		processed, err := imaging.Process(file.Data, Limits(im.settings))
		if err != nil {
			result.failed(skipNotImage, err)
			continue
		}
		if im.tooSmall(processed) {
			result.Skipped = append(result.Skipped, skipSmall)
			continue
		}
		if err := im.propose(ctx, entryID, candidate, store.ImageInput{
			Credit: credit, Licence: store.LicenceUnknown, SourceURL: pageURL,
		}, processed, result); err != nil {
			return err
		}
	}
	return nil
}

// importCommons proposes a file on Wikimedia Commons with its licence and
// author.
func (im *Importer) importCommons(ctx context.Context, entryID int64, name string, budget *int64, result *Result) error {
	files, err := im.commonsInfo(ctx, map[string]string{"titles": "File:" + name})
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("Wikimedia Commons has no file %q", name)
	}
	return im.importCommonsFile(ctx, entryID, files[0], budget, result)
}

func (im *Importer) importCommonsFile(ctx context.Context, entryID int64, info commonsInfo, budget *int64, result *Result) error {
	known, err := im.store.KnownImageFile(ctx, entryID, info.page)
	if err != nil {
		return err
	}
	if known {
		result.Skipped = append(result.Skipped, skipKnown)
		return nil
	}
	file, err := im.fetcher.FetchFile(ctx, info.file, "image/*", min(im.settings.MaxBytes, *budget))
	if err != nil {
		return err
	}
	*budget -= int64(len(file.Data))
	processed, err := imaging.Process(file.Data, Limits(im.settings))
	if err != nil {
		return err
	}
	if im.tooSmall(processed) {
		result.Skipped = append(result.Skipped, skipSmall)
		return nil
	}
	return im.propose(ctx, entryID, info.page, info.input, processed, result)
}

func (im *Importer) propose(ctx context.Context, entryID int64, fileURL string, in store.ImageInput, processed imaging.Processed, result *Result) error {
	_, err := im.store.ProposeImage(ctx, store.NewImage{
		ImageInput: in, EntryID: entryID, FileURL: fileURL, Source: result.source, Image: processed,
	})
	if errors.Is(err, store.ErrAlreadyKnown) {
		result.Skipped = append(result.Skipped, skipKnown)
		return nil
	}
	if err != nil {
		return err
	}
	result.Proposed++
	return nil
}

func (im *Importer) tooSmall(p imaging.Processed) bool {
	return max(p.Full.Width, p.Full.Height) < im.settings.MinSide
}

// commonsInfo is what Commons says about a file.
type commonsInfo struct {
	page      string // the file's page on Commons
	file      string // the address of a copy at most 1920 pixels wide
	mediaType string // of the file as uploaded
	input     store.ImageInput
}

// commonsWidth is a width Wikimedia keeps thumbnails at.
const commonsWidth = 1920

// commonsInfo asks Commons about the files that which selects, such as by
// "titles".
func (im *Importer) commonsInfo(ctx context.Context, which map[string]string) ([]commonsInfo, error) {
	query := url.Values{
		"action":              {"query"},
		"format":              {"json"},
		"formatversion":       {"2"},
		"prop":                {"imageinfo"},
		"iiprop":              {"url|extmetadata|mime"},
		"iiurlwidth":          {fmt.Sprint(commonsWidth)},
		"iiextmetadatafilter": {"Artist|LicenseShortName|LicenseUrl|ObjectName|Copyrighted"},
	}
	for key, value := range which {
		query.Set(key, value)
	}
	// The call takes its turn with the other requests to Wikimedia.
	answerFile, err := im.fetcher.FetchAPI(ctx, im.settings.CommonsAPI+"?"+query.Encode(), "application/json", 2<<20)
	if err != nil {
		return nil, fmt.Errorf("asking Wikimedia Commons: %w", err)
	}
	var answer struct {
		Query struct {
			Pages []struct {
				Title     string             `json:"title"`
				ImageInfo []commonsImageInfo `json:"imageinfo"`
			} `json:"pages"`
		} `json:"query"`
	}
	if err := json.Unmarshal(answerFile.Data, &answer); err != nil {
		return nil, fmt.Errorf("reading Wikimedia Commons' answer: %w", err)
	}
	var files []commonsInfo
	for _, page := range answer.Query.Pages {
		// A file that does not exist has none.
		if len(page.ImageInfo) == 0 {
			continue
		}
		info, err := page.ImageInfo[0].read(strings.TrimPrefix(page.Title, "File:"))
		if err != nil {
			return nil, err
		}
		files = append(files, info)
	}
	return files, nil
}

// commonsImageInfo is a file as Commons' API describes it.
type commonsImageInfo struct {
	ThumbURL       string `json:"thumburl"`
	URL            string `json:"url"`
	DescriptionURL string `json:"descriptionurl"`
	Mime           string `json:"mime"`
	ExtMetadata    map[string]struct {
		Value any `json:"value"`
	} `json:"extmetadata"`
}

// read takes what the portal needs of the file called name.
func (info commonsImageInfo) read(name string) (commonsInfo, error) {
	meta := func(key string) string {
		if v, ok := info.ExtMetadata[key]; ok {
			if s, ok := v.Value.(string); ok {
				return plainText(s)
			}
		}
		return ""
	}
	file := info.ThumbURL
	if file == "" {
		file = info.URL
	}
	if file == "" || info.DescriptionURL == "" {
		return commonsInfo{}, fmt.Errorf("Wikimedia Commons gave no address for %q", name)
	}
	licenceName := meta("LicenseShortName")
	licence := store.LicenceOpen
	if licenceName == "" {
		// Commons only keeps free files, but without a named licence the
		// credit cannot be shown properly.
		licence = store.LicenceUnknown
	}
	credit := meta("Artist")
	if credit == "" {
		credit = "Wikimedia Commons"
	} else {
		credit += ", via Wikimedia Commons"
	}
	alt := meta("ObjectName")
	if alt == "" {
		alt = strings.ReplaceAll(name, "_", " ")
		if dot := strings.LastIndex(alt, "."); dot > 0 {
			alt = alt[:dot]
		}
	}
	return commonsInfo{
		page:      info.DescriptionURL,
		file:      file,
		mediaType: info.Mime,
		input: store.ImageInput{
			Alt:         truncate(alt, 300),
			Credit:      truncate(credit, 300),
			Licence:     licence,
			LicenceName: truncate(licenceName, 100),
			LicenceURL:  meta("LicenseUrl"),
			SourceURL:   info.DescriptionURL,
		},
	}, nil
}

// commonsFile finds the name of a file on Wikimedia Commons in an address:
// a file page, a Special:FilePath address as Wikidata gives them, or the
// address of the file or one of its thumbnails.
func commonsFile(rawURL string) (string, bool) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", false
	}
	switch u.Host {
	case "commons.wikimedia.org", "commons.m.wikimedia.org":
		path, err := url.PathUnescape(u.EscapedPath())
		if err != nil {
			return "", false
		}
		for _, prefix := range []string{"/wiki/File:", "/wiki/Special:FilePath/"} {
			if name, ok := strings.CutPrefix(path, prefix); ok && name != "" {
				return strings.ReplaceAll(name, " ", "_"), true
			}
		}
	case "upload.wikimedia.org", "thumb.wikimedia.org":
		// /wikipedia/commons/c/c6/Name.jpg or
		// /wikipedia/commons/thumb/c/c6/Name.jpg/250px-Name.jpg; Wikipedia
		// serves thumbnails from thumb.wikimedia.org.
		parts := strings.Split(u.EscapedPath(), "/")
		if len(parts) < 6 || parts[1] != "wikipedia" || parts[2] != "commons" {
			return "", false
		}
		segment := parts[5]
		if parts[3] == "thumb" {
			if len(parts) < 7 {
				return "", false
			}
			segment = parts[6]
		}
		name, err := url.PathUnescape(segment)
		return name, err == nil && name != ""
	}
	return "", false
}

var (
	tags             = regexp.MustCompile(`<[^>]*>`)
	spaceBeforePoint = regexp.MustCompile(`\s+([.,;:!?)])`)
	spaceAfterParen  = regexp.MustCompile(`\(\s+`)
)

// plainText turns the bit of HTML Commons gives for an author or licence
// into text.
func plainText(s string) string {
	text := strings.Join(strings.Fields(html.UnescapeString(tags.ReplaceAllString(s, " "))), " ")
	text = spaceBeforePoint.ReplaceAllString(text, "$1")
	return spaceAfterParen.ReplaceAllString(text, "(")
}

func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

func hostOf(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	return strings.TrimPrefix(u.Hostname(), "www.")
}
