package imageimport

import (
	"context"
	"errors"
	"net/url"
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/fetch"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/imaging"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/openverse"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
)

// PictureSearcher finds openly licensed pictures; *openverse.Client is one.
type PictureSearcher interface {
	Search(ctx context.Context, text string, licences []string) ([]openverse.Picture, error)
}

// Reasons for leaving out a picture that a search found.
const (
	skipUnnamed = "not named after the entry"
	skipCopy    = "also on Wikimedia Commons"
	skipCreator = "by a photographer with enough pictures here"
	skipEnough  = "beyond the number taken at a time"
)

// ImportOpen searches for openly licensed pictures of an entry by its names,
// and proposes those whose title or tags have one of the names.
func (im *Importer) ImportOpen(ctx context.Context, entryID int64) (Result, error) {
	result := Result{source: store.ImportOpenverse}
	settings := im.settings.Openverse
	if im.pictures == nil || settings == nil {
		return result, errors.New("the portal does not search Openverse")
	}
	entry, err := im.store.Entry(ctx, entryID)
	if err != nil {
		return result, err
	}
	names := append([]string{entry.Title}, entry.Aliases...)
	var found []openverse.Picture
	seen := map[string]bool{}
	for _, name := range searchNames(names, settings.Names) {
		pictures, err := im.pictures.Search(ctx, name, settings.Licences)
		if err != nil {
			return result, err
		}
		for _, p := range pictures {
			if !seen[p.Page] {
				seen[p.Page] = true
				found = append(found, p)
			}
		}
	}

	budget := im.settings.MaxBytesPerSource
	byCreator := map[string]int{}
	for _, p := range im.choose(found, names, &result) {
		if result.Proposed >= settings.PerEntry {
			result.Skipped = append(result.Skipped, skipEnough)
			continue
		}
		if p.Creator != "" && byCreator[p.Creator] >= settings.PerCreator {
			result.Skipped = append(result.Skipped, skipCreator)
			continue
		}
		if budget <= 0 {
			result.Skipped = append(result.Skipped, skipBudget)
			continue
		}
		before := result.Proposed
		if name, ok := commonsFile(p.File); ok {
			// Commons has the picture larger, and its licence as it is now.
			err = im.importCommons(ctx, entryID, name, &budget, &result)
		} else {
			err = im.importPicture(ctx, entryID, p, &budget, &result)
		}
		if err != nil {
			if ctx.Err() != nil {
				return result, ctx.Err()
			}
			result.failed(skipFailed, err)
			continue
		}
		byCreator[p.Creator] += result.Proposed - before
	}
	return result, nil
}

// choose keeps the pictures that have one of the names, those that also
// name the portal's subject first. Of a picture that Commons took over from
// Flickr, it keeps the one on Commons.
func (im *Importer) choose(found []openverse.Picture, names []string, result *Result) []openverse.Picture {
	var commonsTitles []string
	for _, p := range found {
		if _, ok := commonsFile(p.File); ok {
			commonsTitles = append(commonsTitles, p.Title)
		}
	}
	onCommons := func(p openverse.Picture) bool {
		if p.Source != "flickr" {
			return false
		}
		// Commons' import tools end the title with the picture's Flickr ID.
		id := "(" + path.Base(strings.TrimSuffix(p.Page, "/")) + ")"
		return slices.ContainsFunc(commonsTitles, func(title string) bool { return strings.Contains(title, id) })
	}
	var onSubject, others []openverse.Picture
	for _, p := range found {
		switch {
		case !mentions(p, names):
			result.Skipped = append(result.Skipped, skipUnnamed)
		case onCommons(p):
			result.Skipped = append(result.Skipped, skipCopy)
		case mentions(p, im.settings.Openverse.Subject):
			onSubject = append(onSubject, p)
		default:
			others = append(others, p)
		}
	}
	return append(onSubject, others...)
}

// importPicture proposes a picture with what Openverse says of it.
func (im *Importer) importPicture(ctx context.Context, entryID int64, p openverse.Picture, budget *int64, result *Result) error {
	if !webAddress(p.Page) || !webAddress(p.File) {
		return errors.New("Openverse gave no address for a picture")
	}
	known, err := im.store.KnownImageFile(ctx, entryID, p.Page)
	if err != nil {
		return err
	}
	if known {
		result.Skipped = append(result.Skipped, skipKnown)
		return nil
	}
	file, err := im.fetcher.FetchFile(ctx, p.File, "image/*", min(im.settings.MaxBytes, *budget))
	if err != nil {
		if errors.Is(err, fetch.ErrTooLarge) && *budget < im.settings.MaxBytes {
			result.Skipped = append(result.Skipped, skipBudget)
			return nil
		}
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
	credit := siteName(p.Source)
	if p.Creator != "" {
		credit = p.Creator + ", via " + credit
	}
	licenceURL := p.LicenceURL
	if !webAddress(licenceURL) {
		licenceURL = ""
	}
	return im.propose(ctx, entryID, p.Page, store.ImageInput{
		Alt:         truncate(plainText(p.Title), 300),
		Credit:      truncate(credit, 300),
		Licence:     store.LicenceOpen,
		LicenceName: truncate(p.LicenceName(), 100),
		LicenceURL:  licenceURL,
		SourceURL:   p.Page,
	}, processed, result)
}

func webAddress(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != ""
}

func siteName(source string) string {
	if source == "flickr" {
		return "Flickr"
	}
	return source
}

// searchNames picks at most n names to search for: the first, then the
// first in the other script, as pictures are titled in one or the other,
// then the rest in their order.
func searchNames(names []string, n int) []string {
	var picked []string
	keys := map[string]bool{}
	pick := func(name string) {
		if key := looseKey(name); len(picked) < n && distinctive(key) && !keys[key] {
			keys[key] = true
			picked = append(picked, name)
		}
	}
	pick(names[0])
	for _, name := range names[1:] {
		if latin(name) != latin(names[0]) {
			pick(name)
			break
		}
	}
	for _, name := range names[1:] {
		pick(name)
	}
	return picked
}

// mentions tells whether a picture's title or one of its tags has one of
// the names.
func mentions(p openverse.Picture, names []string) bool {
	texts := []string{looseKey(plainText(p.Title))}
	for _, tag := range p.Tags {
		texts = append(texts, looseKey(tag))
	}
	for _, name := range names {
		key := looseKey(name)
		if distinctive(key) && slices.ContainsFunc(texts, func(text string) bool { return strings.Contains(text, key) }) {
			return true
		}
	}
	return false
}

// looseKey is store.NameKey without accents on Latin letters, as those who
// title pictures often leave them out: Hyōgo is Hyogo.
func looseKey(name string) string {
	plain := strings.Map(func(r rune) rune {
		if r >= 0x300 && r <= 0x36f {
			return -1
		}
		return r
	}, norm.NFD.String(name))
	return store.NameKey(plain)
}

// distinctive tells whether a name's key is long enough to tell a work by:
// "CO44" is found in much else.
func distinctive(key string) bool {
	if latin(key) {
		return utf8.RuneCountInString(key) >= 6
	}
	return utf8.RuneCountInString(key) >= 3
}

// latin tells whether a name has no letters of other scripts.
func latin(name string) bool {
	return !strings.ContainsFunc(name, func(r rune) bool { return unicode.IsLetter(r) && !unicode.Is(unicode.Latin, r) })
}
