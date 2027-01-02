package web

import (
	"errors"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/config"
	"html/template"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/textdiff"
)

// Longest values a form may set, in characters.
const (
	maxTitle      = 300
	maxAnnotation = 2000
	maxExcerpt    = 4000
	maxPost       = 100_000
	maxURL        = 2000
)

// curatorPage is the data of every curator page; each page uses its part.
type curatorPage struct {
	Portal       portal
	CanSignOut   bool
	PendingCount int
	Error        string

	Proposals   []store.Proposal
	NewProposal store.ProposalInput
	Entries     []store.Entry
	Types       []string
	NewEntry    store.EntryInput
	Entry       store.Entry
	EntryForm   store.EntryInput
	// KeepForm shows EntryForm as the curator typed it, not the stored
	// entry.
	KeepForm bool
	// Locations is the text of the locations field: an entry's, or what
	// the curator typed.
	Locations string
	Resources []store.Resource
	NewLink   store.LinkInput

	EntryProposals []store.EntryProposal
	// SameName is, by entry proposal, an entry that shares a name with it.
	SameName map[int64]*sameName
	SeedRun  *store.SeedRun
	// CommonsURL is the category that works are proposed from, empty for
	// none, and CommonsRun the latest look at it.
	CommonsURL    string
	CommonsRun    *store.SeedRun
	Seeding       bool
	NewEntryCount int

	// LocationProposals are the suggested locations, LocationCount how
	// many wait, and Unlocated the entries without a location.
	LocationProposals []store.LocationProposal
	LocationCount     int
	Unlocated         []store.Entry
	// Map is set on a page that has a map.
	Map *pageMap
	// Describing tells whether a model describes the proposed images.
	Describing bool
	// OpenImages tells whether Openverse is searched for pictures, and
	// OpenImageSearches how many such searches wait or are under way.
	OpenImages        bool
	OpenImageSearches int
	// Lookup is the web search to link to, nil for none.
	Lookup *config.Lookup
	// Picker tells whether the page's entry pickers have their script.
	Picker bool

	// Images are the proposed images, EntryImages those of the entry
	// shown.
	Images       []store.Image
	ImageCount   int
	EntryImages  []store.Image
	ImageImports []store.ImageImport
	NewImage     store.ImageInput
	ImportURL    string
	Licences     []string

	// Sources are where proposals come from, by what they are for.
	Sources []sourceGroup

	// Monitoring and Finding are what the portal searches; SearchRuns
	// the latest monitoring runs, or the entry's searches.
	Monitoring *config.Monitoring
	Finding    bool
	SearchRuns []store.SearchRun
	// SkipSites are the sites whose search results are left out.
	SkipSites []string
	// UnreadablePages are found pages set aside as unreadable.
	UnreadablePages []store.Submission
	MonitorSpent    string
	MonitorBudget   string

	// Research is an entry's research, newest first; Researching tells
	// whether the portal can research, at most ResearchCost an entry.
	Research       []store.Research
	LatestResearch map[int64]*store.Research
	Researching    bool

	// PostDraft is the entry's draft of its post not yet reviewed, if any,
	// and PostDiff how it differs from the post it was drafted against;
	// PostOutdated says the post changed since. PostCost is the most one
	// draft can cost.
	PostDraft    *store.PostDraft
	PostDiff     []textdiff.Part
	PostOutdated bool
	PostCost     string
	// PostDrafts are, by entry, the drafts of posts not yet reviewed.
	PostDrafts map[int64]*store.PostDraft
	// PostSourcesChanged are the entry's links whose pages changed since
	// its post was drafted from them.
	PostSourcesChanged []store.ChangedLink

	// LinkReviews says, by link, whether its page changed since its
	// annotation was drafted, and holds its redraft not yet reviewed.
	// AnnotationCost is the most one redraft can cost.
	LinkReviews    map[int64]*linkReview
	AnnotationCost string

	// Selection is paid work on Selected, the entries a curator chose,
	// which SelectionCost bounds, EachCost an entry; OverBudget says it is
	// more than curation has left this month.
	Selection     *selection
	Selected      []store.Entry
	Instruction   string
	SelectionCost string
	EachCost      string
	OverBudget    bool

	ResearchCost   string
	CurationSpent  string
	CurationBudget string

	// Counts, Unlinked and Discarded are the health page's; DiscardReason
	// is what a curator typed to discard an entry.
	Counts        store.Counts
	Unlinked      []store.Entry
	Unverified    []store.Entry
	Discarded     []store.Entry
	DiscardReason string
	DeadLinks     []store.DeadLink
	Duplicates    []store.Duplicate
	// Changed are the entries whose links' pages changed since what was
	// drafted from them, and Waiting those with drafts ready for review.
	Changed []changedEntry
	Waiting []store.WaitingDrafts

	Submissions []store.Submission
	SubmitURL   string
	Bookmarklet template.URL
	Drafting    bool
	Spent       string
	Budget      string
}

// formError is a mistake in what a curator typed, shown on the form.
type formError string

func (e formError) Error() string { return string(e) }

func text(r *http.Request, name string, max int, label string) (string, error) {
	value := strings.TrimSpace(r.PostFormValue(name))
	if utf8.RuneCountInString(value) > max {
		return "", formError(label + " is longer than " + strconv.Itoa(max) + " characters.")
	}
	return value, nil
}

func requiredURL(r *http.Request, name, label string) (string, error) {
	raw, err := text(r, name, maxURL, label)
	if err != nil {
		return "", err
	}
	if raw == "" {
		return "", formError(label + " is missing.")
	}
	u, err := webURL(raw)
	if err != nil {
		return "", formError(label + ": " + err.Error() + ".")
	}
	return u, nil
}

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil
}

func formID(r *http.Request, name string) int64 {
	id, _ := strconv.ParseInt(r.PostFormValue(name), 10, 64)
	return id
}

func formYear(r *http.Request, field string) (int, error) {
	raw := strings.TrimSpace(r.PostFormValue(field))
	if raw == "" {
		return 0, nil
	}
	year, err := strconv.Atoi(raw)
	if err != nil || year < 1 || year > 9999 {
		return 0, formError("Year must be a number such as 1989, or empty.")
	}
	return year, nil
}

func linkForm(r *http.Request) (store.LinkInput, error) {
	var in store.LinkInput
	var err error
	if in.URL, err = requiredURL(r, "url", "The link"); err != nil {
		return in, err
	}
	if in.Title, err = text(r, "title", maxTitle, "The title"); err != nil {
		return in, err
	}
	in.Annotation, err = text(r, "annotation", maxAnnotation, "The annotation")
	return in, err
}

// maxAliases bounds an entry's other names.
const maxAliases = 50

// formAliases reads other names, one per line.
func formAliases(r *http.Request) ([]string, error) {
	var aliases []string
	for _, line := range strings.Split(r.PostFormValue("aliases"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if len(line) > maxTitle {
			return nil, formError("An other name is longer than " + strconv.Itoa(maxTitle) + " characters.")
		}
		aliases = append(aliases, line)
	}
	if len(aliases) > maxAliases {
		return nil, formError("An entry has at most " + strconv.Itoa(maxAliases) + " other names.")
	}
	return aliases, nil
}

// entryForm reads an entry form. An empty slug is made from the title.
func entryForm(r *http.Request) (store.EntryInput, error) {
	var in store.EntryInput
	var err error
	if in.Title, err = text(r, "title", maxTitle, "The title"); err != nil {
		return in, err
	}
	if in.Title == "" {
		return in, formError("The title is missing.")
	}
	if in.Type, err = text(r, "type", maxTitle, "The type"); err != nil {
		return in, err
	}
	if in.Year, err = formYear(r, "year"); err != nil {
		return in, err
	}
	if in.Post, err = text(r, "post", maxPost, "The post"); err != nil {
		return in, err
	}
	if in.Aliases, err = formAliases(r); err != nil {
		return in, err
	}
	if in.Locations, err = formLocations(r); err != nil {
		return in, err
	}
	in.Slug = strings.TrimSpace(r.PostFormValue("slug"))
	if in.Slug == "" {
		in.Slug = slugify(in.Title)
	} else if !validSlug(in.Slug) {
		return in, formError("The address may only contain lower-case letters, digits and hyphens, such as " + slugify(in.Slug) + ".")
	}
	return in, nil
}

// entryInput is an entry as its form sets it, for changing some of its
// fields and keeping the others.
func entryInput(e store.Entry) store.EntryInput {
	return store.EntryInput{Slug: e.Slug, Title: e.Title, Type: e.Type, Year: e.Year, Post: e.Post,
		Aliases: e.Aliases, Locations: e.Locations}
}

// handleFormError shows a form mistake on the page, or fails on anything
// else.
func (s *server) handleFormError(w http.ResponseWriter, err error, show func(message string)) {
	var fe formError
	if errors.As(err, &fe) {
		show(fe.Error())
		return
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		show("The form is too large.")
		return
	}
	s.internalError(w, err)
}

// Inbox

func (s *server) showInbox(w http.ResponseWriter, r *http.Request) {
	s.renderInbox(w, r, http.StatusOK, curatorPage{})
}

func (s *server) renderInbox(w http.ResponseWriter, r *http.Request, status int, page curatorPage) {
	var err error
	if page.Proposals, err = s.Store.PendingProposals(r.Context()); err != nil {
		s.internalError(w, err)
		return
	}
	if page.Entries, err = s.Store.Entries(r.Context()); err != nil {
		s.internalError(w, err)
		return
	}
	page.Types = types(page.Entries)
	if err := s.inboxExtras(r, &page); err != nil {
		s.internalError(w, err)
		return
	}
	s.renderCurator(w, r, status, "inbox", page)
}

// createProposal adds a proposal by hand. Its source is the page that
// supports it, the link itself unless the curator names another.
func (s *server) createProposal(w http.ResponseWriter, r *http.Request) {
	in, err := s.proposalForm(r)
	if err == nil {
		_, err = s.Store.CreateProposal(r.Context(), in)
		if errors.Is(err, store.ErrAlreadyKnown) {
			err = formError("This source was already reviewed, or waits for review.")
		}
	}
	if err != nil {
		s.handleFormError(w, err, func(message string) {
			s.renderInbox(w, r, http.StatusBadRequest, curatorPage{Error: message, NewProposal: in})
		})
		return
	}
	http.Redirect(w, r, "/curate", http.StatusSeeOther)
}

func (s *server) proposalForm(r *http.Request) (store.ProposalInput, error) {
	in := store.ProposalInput{MadeBy: "curator", EntryID: formID(r, "entry")}
	link, err := linkForm(r)
	in.URL, in.Title, in.Annotation = link.URL, link.Title, link.Annotation
	if err != nil {
		return in, err
	}
	if in.Excerpt, err = text(r, "excerpt", maxExcerpt, "The excerpt"); err != nil {
		return in, err
	}
	in.SourceURL = in.URL
	if strings.TrimSpace(r.PostFormValue("source")) != "" {
		if in.SourceURL, err = requiredURL(r, "source", "The source"); err != nil {
			return in, err
		}
	}
	return in, nil
}

func (s *server) approveProposal(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	link, err := linkForm(r)
	entryID := formID(r, "entry")
	if err == nil && entryID == 0 {
		err = formError("Choose the entry the link belongs to.")
	}
	if err == nil {
		_, err = s.Store.ApproveProposal(r.Context(), id, entryID, link, r.PostFormValue("page_images") != "")
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		err = formError("The proposal or its entry no longer exists.")
	case errors.Is(err, store.ErrNotPending):
		err = formError("The proposal was already reviewed.")
	}
	if err != nil {
		s.handleFormError(w, err, func(message string) {
			s.renderInbox(w, r, http.StatusBadRequest, curatorPage{Error: message})
		})
		return
	}
	s.wakeWorker()
	http.Redirect(w, r, "/curate", http.StatusSeeOther)
}

// approveProposalAsNewEntry adds the entry the curator wrote on a
// proposal's card and publishes the link on it.
func (s *server) approveProposalAsNewEntry(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	link, err := linkForm(r)
	var entry store.EntryInput
	if err == nil {
		entry, err = newEntryForm(r)
	}
	var entryID int64
	if err == nil {
		entryID, err = s.Store.ApproveProposalAsNewEntry(r.Context(), id, entry, link, r.PostFormValue("page_images") != "")
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		err = formError("The proposal no longer exists.")
	case errors.Is(err, store.ErrNotPending):
		err = formError("The proposal was already reviewed.")
	}
	if err != nil {
		s.handleFormError(w, err, func(message string) {
			s.renderInbox(w, r, http.StatusBadRequest, curatorPage{Error: message})
		})
		return
	}
	s.wakeWorker()
	http.Redirect(w, r, "/curate/entries/"+strconv.FormatInt(entryID, 10), http.StatusSeeOther)
}

// newEntryForm reads the new entry on a proposal's card, whose fields are
// apart from the link's.
func newEntryForm(r *http.Request) (store.EntryInput, error) {
	var in store.EntryInput
	var err error
	if in.Title, err = text(r, "entry_title", maxTitle, "The new entry's title"); err != nil {
		return in, err
	}
	if in.Title == "" {
		return in, formError("The new entry needs a title.")
	}
	if in.Type, err = text(r, "entry_type", maxTitle, "The new entry's type"); err != nil {
		return in, err
	}
	if in.Year, err = formYear(r, "entry_year"); err != nil {
		return in, err
	}
	in.Slug = slugify(in.Title)
	return in, nil
}

func (s *server) rejectProposal(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	err := s.Store.RejectProposal(r.Context(), id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		err = formError("The proposal no longer exists.")
	case errors.Is(err, store.ErrNotPending):
		err = formError("The proposal was already reviewed.")
	}
	if err != nil {
		s.handleFormError(w, err, func(message string) {
			s.renderInbox(w, r, http.StatusBadRequest, curatorPage{Error: message})
		})
		return
	}
	http.Redirect(w, r, "/curate", http.StatusSeeOther)
}

// Entries

func (s *server) showEntries(w http.ResponseWriter, r *http.Request) {
	s.renderEntries(w, r, http.StatusOK, curatorPage{})
}

func (s *server) renderEntries(w http.ResponseWriter, r *http.Request, status int, page curatorPage) {
	var err error
	if page.Entries, err = s.Store.Entries(r.Context()); err != nil {
		s.internalError(w, err)
		return
	}
	page.Types = types(page.Entries)
	page.Researching = s.Researching
	if s.Researching {
		if page.PostDrafts, err = s.Store.OpenPostDrafts(r.Context()); err != nil {
			s.internalError(w, err)
			return
		}
	}
	s.renderCurator(w, r, status, "entries", page)
}

// types lists the entry types in use, for the curator to pick from.
func types(entries []store.Entry) []string {
	var list []string
	for _, e := range entries {
		if e.Type != "" && !slices.Contains(list, e.Type) {
			list = append(list, e.Type)
		}
	}
	slices.Sort(list)
	return list
}

func (s *server) createEntry(w http.ResponseWriter, r *http.Request) {
	in, err := entryForm(r)
	var id int64
	if err == nil {
		id, err = s.Store.CreateEntry(r.Context(), in)
	}
	if err != nil {
		s.handleFormError(w, err, func(message string) {
			s.renderEntries(w, r, http.StatusBadRequest, curatorPage{Error: message, NewEntry: in, Locations: r.PostFormValue("locations")})
		})
		return
	}
	http.Redirect(w, r, "/curate/entries/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
}

func (s *server) showEditEntry(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	s.renderEditEntry(w, r, id, http.StatusOK, curatorPage{})
}

// renderEditEntry shows an entry's form, filled with the stored entry
// unless page.KeepForm is set.
func (s *server) renderEditEntry(w http.ResponseWriter, r *http.Request, id int64, status int, page curatorPage) {
	entry, err := s.Store.Entry(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		s.notFound(w, r)
		return
	}
	if err != nil {
		s.internalError(w, err)
		return
	}
	page.Entry = entry
	if !page.KeepForm {
		page.EntryForm = entryInput(entry)
		page.Locations = joinLocations(entry.Locations)
	}
	if page.Resources, err = s.Store.Resources(r.Context(), id); err != nil {
		s.internalError(w, err)
		return
	}
	if page.EntryImages, err = s.Store.EntryImages(r.Context(), id, false); err != nil {
		s.internalError(w, err)
		return
	}
	if page.ImageImports, err = s.Store.ImageImports(r.Context(), id, imageImportsShown); err != nil {
		s.internalError(w, err)
		return
	}
	entries, err := s.Store.Entries(r.Context())
	if err != nil {
		s.internalError(w, err)
		return
	}
	page.OpenImages = s.OpenImages
	page.Types = types(entries)
	for _, e := range entries {
		if e.ID != id {
			page.Entries = append(page.Entries, e)
		}
	}
	if s.Finding {
		page.Finding = true
		if page.SearchRuns, err = s.Store.SearchRuns(r.Context(), store.SearchFind, id, 3); err != nil {
			s.internalError(w, err)
			return
		}
	}
	if err := s.fillResearch(r, &page); err != nil {
		s.internalError(w, err)
		return
	}
	if err := s.fillRedrafts(r, &page); err != nil {
		s.internalError(w, err)
		return
	}
	page.Map = s.curatorMap()
	s.withMap(w, r, page.Map, func(w http.ResponseWriter) { s.renderCurator(w, r, status, "edit-entry", page) })
}

func (s *server) updateEntry(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	in, err := entryForm(r)
	if err == nil {
		err = s.Store.UpdateEntry(r.Context(), id, in)
	}
	if errors.Is(err, store.ErrNotFound) {
		s.notFound(w, r)
		return
	}
	if err != nil {
		s.handleFormError(w, err, func(message string) {
			s.renderEditEntry(w, r, id, http.StatusBadRequest, curatorPage{Error: message, EntryForm: in, KeepForm: true,
				Locations: r.PostFormValue("locations")})
		})
		return
	}
	http.Redirect(w, r, "/curate/entries/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
}

func (s *server) addLink(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	in, err := linkForm(r)
	if err == nil {
		_, err = s.Store.AddLink(r.Context(), id, in)
	}
	if errors.Is(err, store.ErrNotFound) {
		s.notFound(w, r)
		return
	}
	if err != nil {
		s.handleFormError(w, err, func(message string) {
			s.renderEditEntry(w, r, id, http.StatusBadRequest, curatorPage{Error: message, NewLink: in})
		})
		return
	}
	http.Redirect(w, r, "/curate/entries/"+strconv.FormatInt(id, 10)+"#links", http.StatusSeeOther)
}

// resourceOf finds the resource a link form posts to, so that the curator
// returns to its entry.
func (s *server) resourceOf(w http.ResponseWriter, r *http.Request) (store.Resource, bool) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return store.Resource{}, false
	}
	resource, err := s.Store.Resource(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		s.notFound(w, r)
		return store.Resource{}, false
	}
	if err != nil {
		s.internalError(w, err)
		return store.Resource{}, false
	}
	return resource, true
}

func (s *server) backToLinks(w http.ResponseWriter, r *http.Request, entryID int64) {
	http.Redirect(w, r, "/curate/entries/"+strconv.FormatInt(entryID, 10)+"#links", http.StatusSeeOther)
}

func (s *server) updateLink(w http.ResponseWriter, r *http.Request) {
	resource, ok := s.resourceOf(w, r)
	if !ok {
		return
	}
	in, err := linkForm(r)
	if err == nil {
		err = s.Store.UpdateLink(r.Context(), resource.ID, in)
	}
	if err != nil {
		s.handleFormError(w, err, func(message string) {
			s.renderEditEntry(w, r, resource.EntryID, http.StatusBadRequest, curatorPage{Error: message})
		})
		return
	}
	s.backToLinks(w, r, resource.EntryID)
}

func (s *server) deleteLink(w http.ResponseWriter, r *http.Request) {
	resource, ok := s.resourceOf(w, r)
	if !ok {
		return
	}
	if err := s.Store.DeleteResource(r.Context(), resource.ID); err != nil {
		s.internalError(w, err)
		return
	}
	s.backToLinks(w, r, resource.EntryID)
}

func (s *server) moveLink(w http.ResponseWriter, r *http.Request) {
	resource, ok := s.resourceOf(w, r)
	if !ok {
		return
	}
	if err := s.Store.MoveResource(r.Context(), resource.ID, r.PostFormValue("direction") == "up"); err != nil {
		s.internalError(w, err)
		return
	}
	s.backToLinks(w, r, resource.EntryID)
}
