// Package submit turns submitted URLs into proposals: it reads each page
// and, when the portal has a model, has it drafted.
package submit

import (
	"context"
	"errors"
	"log"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/draft"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/fetch"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
)

// Worker works through the queued submissions, one at a time.
type Worker struct {
	Store   *store.Store
	Fetcher *fetch.Fetcher
	// Drafter is nil when the portal has no model.
	Drafter *draft.Drafter
	// Wake, when sent to, makes a waiting worker look at once.
	Wake chan struct{}
}

// Run works until ctx ends. Work cut short by a stop is taken up again:
// on start, submissions under way are queued again and calls under way
// are counted at what they reserved.
func (w *Worker) Run(ctx context.Context) error {
	if err := w.Store.RequeueInterrupted(ctx); err != nil {
		return err
	}
	if err := w.Store.SettleInterrupted(ctx); err != nil {
		return err
	}
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		for {
			worked, err := w.ProcessNext(ctx)
			if err != nil {
				log.Printf("submissions: %v", err)
				break
			}
			if !worked {
				break
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-w.Wake:
		case <-ticker.C:
		}
	}
}

// ProcessNext turns the oldest queued submission into a proposal, or
// records why it could not. It returns false when nothing was queued.
func (w *Worker) ProcessNext(ctx context.Context) (bool, error) {
	sub, ok, err := w.Store.ClaimSubmission(ctx)
	if err != nil || !ok {
		return false, err
	}
	proposal, snapshot, err := w.prepare(ctx, sub)
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return true, w.Store.FailSubmission(ctx, sub.ID, failure(err))
	}
	if _, err := w.Store.CompleteSubmission(ctx, sub.ID, snapshot, proposal); err != nil {
		return true, err
	}
	return true, nil
}

func (w *Worker) prepare(ctx context.Context, sub store.Submission) (store.ProposalInput, store.Snapshot, error) {
	page, err := w.Fetcher.Fetch(ctx, sub.URL)
	if err != nil {
		return store.ProposalInput{}, store.Snapshot{}, err
	}
	snapshot := store.Snapshot{
		URL: page.URL, FinalURL: page.FinalURL, Fetched: page.Fetched, ContentType: page.ContentType,
		Title: page.Title, Text: page.Text, SHA256: page.SHA256,
	}
	proposal := store.ProposalInput{
		URL:       sub.URL,
		SourceURL: sub.URL,
		Title:     page.Title,
		Excerpt:   opening(page.Text, 300),
		MadeBy:    "curator",
	}
	if w.Drafter == nil {
		return proposal, snapshot, nil
	}
	catalog, err := w.Store.Entries(ctx)
	if err != nil {
		return store.ProposalInput{}, store.Snapshot{}, err
	}
	d, err := w.Drafter.Draft(ctx, page, catalog)
	if err != nil {
		return store.ProposalInput{}, store.Snapshot{}, err
	}
	proposal.MadeBy = "model"
	proposal.EntryID = d.EntryID
	if d.Title != "" {
		proposal.Title = d.Title
	}
	proposal.Annotation = d.Annotation
	if d.Excerpt != "" {
		proposal.Excerpt = d.Excerpt
	}
	proposal.Model = d.Model
	proposal.PromptVersion = d.Prompt
	proposal.Confidence = d.Confidence
	proposal.Reason = d.Reason
	return proposal, snapshot, nil
}

// failure says why a submission failed, for the curator.
func failure(err error) string {
	switch {
	case errors.Is(err, store.ErrOverBudget):
		return "Paused: drafting it would go over this month's budget. Retry when the budget allows."
	case errors.Is(err, fetch.ErrDisallowed):
		return "The site's robots.txt asks robots not to read this page."
	default:
		return err.Error()
	}
}

// opening returns the start of text, cut at a word where it can be.
func opening(text string, max int) string {
	if utf8.RuneCountInString(text) <= max {
		return text
	}
	cut := string([]rune(text)[:max])
	if i := strings.LastIndexAny(cut, " \n"); i > max/2 {
		cut = cut[:i]
	}
	return cut + "…"
}

// Normalize gives the address a submission is known by: without a
// fragment or tracking parameters, with a lower-case host.
func Normalize(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", err
	}
	u.Fragment, u.RawFragment = "", ""
	u.Host = strings.ToLower(u.Host)
	query := u.Query()
	removed := false
	for key := range query {
		if strings.HasPrefix(strings.ToLower(key), "utm_") || key == "fbclid" || key == "gclid" {
			query.Del(key)
			removed = true
		}
	}
	// Re-encoding sorts the parameters, so only do it when one went.
	if removed {
		u.RawQuery = query.Encode()
	}
	return u.String(), nil
}
