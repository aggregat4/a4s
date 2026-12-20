// Package linkcheck checks the catalog's published links, one at a time,
// and looks for an archived copy of each that dies.
//
// A link is checked when it was never checked, and then every configured
// number of days. A link that fails is checked again a day later and is
// dead when it fails a second time in a row, so that a site down for an
// afternoon is not given up on. A site that refuses robots (401, 403 or
// 429) and one whose robots.txt keeps robots out are not failures: the
// page may well be there for readers.
//
// A link whose annotation or post was drafted from its page is read again
// when it answers, so that the curator learns when the page changed.
package linkcheck

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/config"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/fetch"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
)

// retry is how long a link that failed once waits for its second check.
const retry = 24 * time.Hour

// deadAfter is how many failures in a row make a link dead.
const deadAfter = 2

// Checker checks links.
type Checker struct {
	store   *store.Store
	fetcher *fetch.Fetcher
	every   time.Duration
	archive string
}

// New returns a Checker for a portal's link settings.
func New(db *store.Store, fetcher *fetch.Fetcher, settings config.Links) *Checker {
	return &Checker{
		store:   db,
		fetcher: fetcher,
		every:   time.Duration(settings.EveryDays) * 24 * time.Hour,
		archive: settings.Archive,
	}
}

// CheckNext checks the link that is due first. It returns false when none
// is due.
func (c *Checker) CheckNext(ctx context.Context) (bool, error) {
	link, ok, err := c.store.DueLink(ctx, c.every, retry)
	if err != nil || !ok {
		return false, err
	}
	check := c.check(ctx, link)
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if err := c.store.RecordLinkCheck(ctx, link.ID, link.URL, check); err != nil {
		return true, err
	}
	if check.State != store.LinkOK || !link.DraftedFrom {
		return true, nil
	}
	// A page that cannot be read as text now, such as one that is a
	// file, keeps the page as read before.
	page, err := c.fetcher.Fetch(ctx, link.URL)
	if err != nil {
		return true, ctx.Err()
	}
	return true, c.store.RecordPageRead(ctx, link.ID, link.URL, store.Snapshot{
		URL: link.URL, FinalURL: page.FinalURL, Fetched: page.Fetched, ContentType: page.ContentType,
		Title: page.Title, Text: page.Text, SHA256: page.SHA256,
	})
}

// check asks for the link and judges the answer against the link's past.
func (c *Checker) check(ctx context.Context, link store.Resource) store.LinkCheck {
	status, err := c.fetcher.Check(ctx, link.URL)
	switch {
	case errors.Is(err, fetch.ErrDisallowed):
		return store.LinkCheck{State: store.LinkUnchecked, Note: "robots.txt asks robots not to read it."}
	case err != nil:
		return c.failed(ctx, link, "could not be reached: "+reason(err))
	case status.Code >= 200 && status.Code < 400:
		check := store.LinkCheck{State: store.LinkOK, Note: "answered " + status.Text + "."}
		if status.FinalURL != link.URL {
			check.Note = "led to " + status.FinalURL + "."
		}
		return check
	case status.Code == http.StatusUnauthorized || status.Code == http.StatusForbidden ||
		status.Code == http.StatusTooManyRequests:
		return store.LinkCheck{State: store.LinkRefused, Note: "answered " + status.Text + " to a robot."}
	default:
		return c.failed(ctx, link, "answered "+status.Text)
	}
}

// failed counts one more failure, and declares the link dead after the
// second in a row, with an archived copy when there is one.
func (c *Checker) failed(ctx context.Context, link store.Resource, note string) store.LinkCheck {
	check := store.LinkCheck{State: store.LinkFailing, Failures: link.Failures + 1}
	if link.State != store.LinkFailing && link.State != store.LinkDead {
		check.Failures = 1
	}
	if check.Failures < deadAfter {
		check.Note = note + "; checked again in a day."
		return check
	}
	// A link dead already stays dead since then; the store dates a new one.
	check.State, check.Note = store.LinkDead, note+"."
	check.DeadSince, check.ArchiveURL = link.DeadSince, link.ArchiveURL
	if check.ArchiveURL == "" {
		archived, err := c.archived(ctx, link.URL)
		if err == nil {
			check.ArchiveURL = archived
		}
	}
	return check
}

// archived asks the Wayback Machine for its copy of a page closest to now.
// It returns "" when it has none.
func (c *Checker) archived(ctx context.Context, page string) (string, error) {
	file, err := c.fetcher.FetchAPI(ctx, c.archive+"?url="+url.QueryEscape(page), "application/json", 1<<20)
	if err != nil {
		return "", err
	}
	var answer struct {
		Snapshots struct {
			Closest struct {
				Available bool   `json:"available"`
				URL       string `json:"url"`
				Status    string `json:"status"`
			} `json:"closest"`
		} `json:"archived_snapshots"`
	}
	if err := json.Unmarshal(file.Data, &answer); err != nil {
		return "", fmt.Errorf("reading the archive's answer: %w", err)
	}
	closest := answer.Snapshots.Closest
	if !closest.Available || closest.Status != "200" || closest.URL == "" {
		return "", nil
	}
	return strings.Replace(closest.URL, "http://web.archive.org/", "https://web.archive.org/", 1), nil
}

// reason is a failure without the request's address, which the curator
// knows.
func reason(err error) string {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
	}
	return err.Error()
}
