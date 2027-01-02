// Package submit works in the background: it turns submitted URLs into
// proposals, reading each page and, when the portal has a model, having it
// drafted, it seeds the catalog when a curator asks, it looks for
// images at the addresses curators give, it searches for pages: on a
// schedule, and for an entry when a curator asks, and it checks links.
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
	"github.com/aggregat4/a4s/apps/mini-portals/internal/imageimport"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/linkcheck"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/monitor"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/research"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/seed"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
)

// Worker works through the queued submissions, one at a time.
type Worker struct {
	Store   *store.Store
	Fetcher *fetch.Fetcher
	// Drafter is nil when the portal has no model.
	Drafter *draft.Drafter
	// Seeder is nil when the portal has no seed settings.
	Seeder *seed.Seeder
	// Commons is nil when they name no category on Wikimedia Commons.
	Commons *seed.Commons
	// Images proposes images; nil leaves image imports queued.
	Images *imageimport.Importer
	// Monitor works search runs; nil leaves them queued.
	Monitor *monitor.Monitor
	// Researcher researches entries; nil leaves research queued.
	Researcher *research.Researcher
	// MonitorEvery is how often monitoring runs; zero never schedules it.
	MonitorEvery time.Duration
	// Links checks published links, at most LinksPerRun each time the
	// worker looks; nil checks none.
	Links       *linkcheck.Checker
	LinksPerRun int
	// Wake, when sent to, makes a waiting worker look at once.
	Wake chan struct{}
}

// job is one kind of queued work. next works the oldest of it, and returns
// false when there was none.
type job struct {
	name string
	next func(context.Context) (bool, error)
}

// jobs are the kinds of work curators and the schedule queue, in the order
// they are worked: what finds things comes before what drafts from them.
func (w *Worker) jobs() []job {
	return []job{
		{"seeding", w.SeedNext},
		{"image imports", w.ImportNext},
		{"searches", w.SearchNext},
		{"research", w.ResearchNext},
		{"post drafts", w.DraftPostNext},
		{"annotation redrafts", w.RedraftAnnotationNext},
		{"submissions", w.ProcessNext},
		{"image descriptions", w.DescribeImageNext},
	}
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
		if w.MonitorEvery > 0 {
			if _, err := w.Store.QueueMonitorIfDue(ctx, w.MonitorEvery); err != nil {
				log.Printf("monitoring: %v", err)
			}
		}
		for _, job := range w.jobs() {
			for {
				worked, err := job.next(ctx)
				if err != nil {
					log.Printf("%s: %v", job.name, err)
					break
				}
				if !worked {
					break
				}
			}
		}
		// Links come last: drafting what a curator waits for comes first,
		// and work a curator asks for meanwhile stops the checks.
		woken := false
		for range w.linksPerRun() {
			if woken = w.woken(); woken {
				break
			}
			worked, err := w.Links.CheckNext(ctx)
			if err != nil {
				log.Printf("link checks: %v", err)
				break
			}
			if !worked {
				break
			}
		}
		if woken && ctx.Err() == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return nil
		case <-w.Wake:
		case <-ticker.C:
		}
	}
}

// woken tells whether work was queued since the worker last looked.
func (w *Worker) woken() bool {
	select {
	case <-w.Wake:
		return true
	default:
		return false
	}
}

// linksPerRun is how many links to check each time the worker looks.
func (w *Worker) linksPerRun() int {
	if w.Links == nil {
		return 0
	}
	return w.LinksPerRun
}

// ProcessNext turns the oldest queued submission into a proposal, or
// records why it could not. It returns false when nothing was queued.
func (w *Worker) ProcessNext(ctx context.Context) (bool, error) {
	sub, ok, err := w.Store.ClaimSubmission(ctx)
	if err != nil || !ok {
		return false, err
	}
	outcome, err := w.prepare(ctx, sub)
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		// A found page that cannot be read is no work for the curator.
		var unread readError
		if sub.FoundBy != "" && errors.As(err, &unread) {
			return true, w.Store.SetAsideUnreadable(ctx, sub.ID, err.Error(), fetch.Lasting(err))
		}
		reason := failure(err)
		if sub.FoundBy != "" && errors.Is(err, store.ErrOverBudget) {
			reason = "Paused: drafting it would go over this month's budget for monitoring. Retry when the budget allows."
		}
		return true, w.Store.FailSubmission(ctx, sub.ID, reason)
	}
	if outcome.offTopic != "" {
		return true, w.Store.DropSubmission(ctx, sub.ID, outcome.offTopic)
	}
	if outcome.entry != nil {
		_, err = w.Store.CompleteSubmissionAsEntry(ctx, sub.ID, outcome.snapshot, *outcome.entry)
	} else {
		_, err = w.Store.CompleteSubmission(ctx, sub.ID, outcome.snapshot, outcome.link)
	}
	return true, err
}

// SearchNext works the oldest queued search run: it queues the new pages
// it finds for drafting. It returns false when no run was queued.
func (w *Worker) SearchNext(ctx context.Context) (bool, error) {
	if w.Monitor == nil {
		return false, nil
	}
	run, ok, err := w.Store.ClaimSearchRun(ctx)
	if err != nil || !ok {
		return false, err
	}
	result, err := w.Monitor.Run(ctx, run)
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return true, w.Store.FailSearchRun(ctx, run.ID, failure(err))
	}
	return true, w.Store.FinishSearchRun(ctx, run.ID, result.Searches, result.Found, result.Queued, result.Note())
}

// ResearchNext works the oldest queued research: it reads the entry's
// links and keeps the précis a model writes of them. It returns false
// when none was queued.
func (w *Worker) ResearchNext(ctx context.Context) (bool, error) {
	if w.Researcher == nil {
		return false, nil
	}
	run, ok, err := w.Store.ClaimResearch(ctx)
	if err != nil || !ok {
		return false, err
	}
	result, err := w.Researcher.Research(ctx, run)
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		reason := failure(err)
		if errors.Is(err, store.ErrOverBudget) {
			reason = "Researching would go over this month's budget for curation."
		}
		return true, w.Store.FailResearch(ctx, run.ID, reason)
	}
	return true, w.Store.FinishResearch(ctx, run.ID, result)
}

// DraftPostNext works the oldest queued post draft: the model drafts the
// entry's post for review. It returns false when none was queued.
func (w *Worker) DraftPostNext(ctx context.Context) (bool, error) {
	if w.Researcher == nil {
		return false, nil
	}
	d, ok, err := w.Store.ClaimPostDraft(ctx)
	if err != nil || !ok {
		return false, err
	}
	done, err := w.Researcher.DraftPost(ctx, d)
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		reason := failure(err)
		if errors.Is(err, store.ErrOverBudget) {
			reason = "Drafting would go over this month's budget for curation."
		}
		return true, w.Store.FailPostDraft(ctx, d.ID, reason)
	}
	return true, w.Store.FinishPostDraft(ctx, d.ID, done)
}

// RedraftAnnotationNext works the oldest queued annotation redraft: the
// model redrafts a link's annotation from its page. It returns false when
// none was queued.
func (w *Worker) RedraftAnnotationNext(ctx context.Context) (bool, error) {
	if w.Researcher == nil {
		return false, nil
	}
	d, ok, err := w.Store.ClaimAnnotationDraft(ctx)
	if err != nil || !ok {
		return false, err
	}
	done, err := w.Researcher.RedraftAnnotation(ctx, d)
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		reason := failure(err)
		if errors.Is(err, store.ErrOverBudget) {
			reason = "Redrafting would go over this month's budget for curation."
		}
		return true, w.Store.FailAnnotationDraft(ctx, d.ID, reason)
	}
	return true, w.Store.FinishAnnotationDraft(ctx, d.ID, done)
}

// DescribeImageNext has the model describe the oldest image that waits for
// review without a drafted description. It returns false when there is none.
func (w *Worker) DescribeImageNext(ctx context.Context) (bool, error) {
	if w.Researcher == nil || !w.Researcher.ReadsImages() {
		return false, nil
	}
	img, ok, err := w.Store.UndescribedImage(ctx)
	if err != nil || !ok {
		return false, err
	}
	description, err := w.Researcher.DescribeImage(ctx, img)
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		reason := failure(err)
		if errors.Is(err, store.ErrOverBudget) {
			reason = "Describing it would go over this month's budget for curation."
		}
		return true, w.Store.FailImageDescription(ctx, img.ID, reason)
	}
	return true, w.Store.DescribeImage(ctx, img.ID, description)
}

// SeedNext works the oldest queued seed run: it asks Wikidata for the
// portal's works and proposes those not yet known, or for the locations of
// the known works that have none and proposes those. It returns false when
// no run was queued.
func (w *Worker) SeedNext(ctx context.Context) (bool, error) {
	id, kind, ok, err := w.Store.ClaimSeedRun(ctx)
	if err != nil || !ok {
		return false, err
	}
	if w.Seeder == nil || (kind == store.SeedCommons && w.Commons == nil) {
		return true, w.Store.FailSeedRun(ctx, id, "The portal's file has no settings for this.")
	}
	var found, proposed, pictured int
	switch kind {
	case store.SeedLocations:
		found, proposed, err = w.seedLocations(ctx)
	case store.SeedCommons:
		found, proposed, pictured, err = w.seedCommons(ctx)
	default:
		found, proposed, err = w.seedWorks(ctx)
	}
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return true, w.Store.FailSeedRun(ctx, id, err.Error())
	}
	return true, w.Store.FinishSeedRun(ctx, id, found, proposed, pictured)
}

func (w *Worker) seedWorks(ctx context.Context) (found, proposed int, err error) {
	proposals, err := w.Seeder.Proposals(ctx)
	if err != nil {
		return 0, 0, err
	}
	proposed, err = w.Store.ProposeEntries(ctx, proposals)
	return len(proposals), proposed, err
}

func (w *Worker) seedCommons(ctx context.Context) (found, proposed, pictured int, err error) {
	works, err := w.Commons.Proposals(ctx)
	if err != nil {
		return 0, 0, 0, err
	}
	proposed, pictured, err = w.Store.ProposeCommonsWorks(ctx, works)
	return len(works), proposed, pictured, err
}

func (w *Worker) seedLocations(ctx context.Context) (found, proposed int, err error) {
	items, err := w.Store.ItemsWithoutLocation(ctx)
	if err != nil {
		return 0, 0, err
	}
	locations, err := w.Seeder.Locations(ctx, items)
	if err != nil {
		return 0, 0, err
	}
	proposed, err = w.Store.ProposeLocations(ctx, locations)
	return len(locations), proposed, err
}

// ImportNext works the oldest queued image import: it proposes the images
// at its address, or those Openverse finds for its entry. It returns false when none was queued.
func (w *Worker) ImportNext(ctx context.Context) (bool, error) {
	if w.Images == nil {
		return false, nil
	}
	imp, ok, err := w.Store.ClaimImageImport(ctx)
	if err != nil || !ok {
		return false, err
	}
	var result imageimport.Result
	if imp.Source == store.ImportOpenverse {
		result, err = w.Images.ImportOpen(ctx, imp.EntryID)
	} else {
		result, err = w.Images.Import(ctx, imp.EntryID, imp.URL)
	}
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return true, w.Store.FailImageImport(ctx, imp.ID, failure(err))
	}
	return true, w.Store.FinishImageImport(ctx, imp.ID, result.Proposed, result.Note())
}

// outcome is what a submission becomes: a link proposal, or a proposal
// for a new entry with the page as its first link.
type outcome struct {
	snapshot store.Snapshot
	link     store.ProposalInput
	entry    *store.EntryProposalInput
	// offTopic is why a found page is left out: drafting matched it to no
	// entry, old or new.
	offTopic string
}

func (w *Worker) prepare(ctx context.Context, sub store.Submission) (outcome, error) {
	page, err := w.Fetcher.Fetch(ctx, sub.URL)
	if err != nil {
		return outcome{}, readError{err}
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
		FoundBy:   sub.FoundBy,
	}
	if w.Drafter == nil {
		return outcome{snapshot: snapshot, link: proposal}, nil
	}
	catalog, err := w.Store.DraftingCatalog(ctx)
	if err != nil {
		return outcome{}, err
	}
	draftPage := w.Drafter.Draft
	if sub.FoundBy != "" {
		draftPage = w.Drafter.DraftFound
	}
	d, err := draftPage(ctx, page, catalog)
	if err != nil {
		return outcome{}, err
	}
	// A new work the model proposes may be known by one of its names
	// already: as an entry, or as a new entry waiting for review.
	var waitingFor *store.EntryProposal
	if d.NewEntry != nil {
		names := append([]string{d.NewEntry.Title}, d.NewEntry.Aliases...)
		if entry := entryNamed(catalog, names); entry != nil {
			d.EntryID, d.NewEntry = entry.ID, nil
		} else if waitingFor, err = w.entryProposalNamed(ctx, names); err != nil {
			return outcome{}, err
		} else if waitingFor != nil {
			d.NewEntry = nil
		}
	}
	if discarded := discardedEntry(catalog, d.EntryID); discarded != nil {
		// Nothing is proposed for a discarded entry: a found page is left
		// out, and a submitted one waits for no entry.
		note := "It is about " + discarded.Title + ", which was discarded: " + discarded.DiscardReason
		if sub.FoundBy != "" {
			return outcome{offTopic: note}, nil
		}
		d.EntryID = 0
		d.Reason = strings.TrimSpace(d.Reason + " " + note)
	}
	if sub.FoundBy != "" && d.EntryID == 0 && d.NewEntry == nil && waitingFor == nil {
		// A curator chose to submit a page; a search did not.
		reason := d.Reason
		if reason == "" {
			reason = "it is about no work in the catalog."
		}
		return outcome{offTopic: reason}, nil
	}
	if d.NewEntry != nil {
		title := proposal.Title
		if d.Title != "" {
			title = d.Title
		}
		excerpt := proposal.Excerpt
		if d.Excerpt != "" {
			excerpt = d.Excerpt
		}
		return outcome{snapshot: snapshot, entry: &store.EntryProposalInput{
			Title:         d.NewEntry.Title,
			Type:          d.NewEntry.Type,
			Year:          int(d.NewEntry.Year),
			Aliases:       d.NewEntry.Aliases,
			URL:           sub.URL,
			LinkTitle:     title,
			Annotation:    d.Annotation,
			SourceURL:     sub.URL,
			Excerpt:       excerpt,
			MadeBy:        "model",
			Model:         d.Model,
			PromptVersion: d.Prompt,
			Confidence:    d.Confidence,
			Reason:        d.Reason,
			FoundBy:       sub.FoundBy,
		}}, nil
	}
	proposal.MadeBy = "model"
	proposal.EntryID = d.EntryID
	if waitingFor != nil {
		proposal.EntryProposalID = waitingFor.ID
	}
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
	return outcome{snapshot: snapshot, link: proposal}, nil
}

// entryNamed returns the catalog's entry known by one of the names.
func entryNamed(catalog []store.Entry, names []string) *store.Entry {
	keys := nameKeys(names)
	for i := range catalog {
		for _, name := range append([]string{catalog[i].Title}, catalog[i].Aliases...) {
			if keys[store.NameKey(name)] {
				return &catalog[i]
			}
		}
	}
	return nil
}

// entryProposalNamed returns the pending entry proposal known by one of
// the names.
func (w *Worker) entryProposalNamed(ctx context.Context, names []string) (*store.EntryProposal, error) {
	pending, err := w.Store.PendingEntryProposals(ctx)
	if err != nil {
		return nil, err
	}
	keys := nameKeys(names)
	for i := range pending {
		for _, name := range append([]string{pending[i].Title}, pending[i].Aliases...) {
			if keys[store.NameKey(name)] {
				return &pending[i], nil
			}
		}
	}
	return nil, nil
}

func nameKeys(names []string) map[string]bool {
	keys := map[string]bool{}
	for _, name := range names {
		if key := store.NameKey(name); key != "" {
			keys[key] = true
		}
	}
	return keys
}

// discardedEntry returns the catalog's entry with the id when a curator
// discarded it, and nil otherwise.
func discardedEntry(catalog []store.Entry, id int64) *store.Entry {
	for i := range catalog {
		if catalog[i].ID == id && catalog[i].IsDiscarded() {
			return &catalog[i]
		}
	}
	return nil
}

// failure says why a submission failed, for the curator.
// readError is why a submitted page could not be read, as against drafted.
type readError struct{ err error }

func (e readError) Error() string { return e.err.Error() }
func (e readError) Unwrap() error { return e.err }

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
