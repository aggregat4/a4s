package web

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/draft"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/textdiff"
)

// researchEntry queues research on an entry and, when the portal can,
// a search for more of its pages, as "Find sources" does.
func (s *server) researchEntry(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok || !s.Researching {
		s.notFound(w, r)
		return
	}
	entry, err := s.Store.Entry(r.Context(), id)
	if err == nil && entry.IsDiscarded() {
		s.renderEditEntry(w, r, id, http.StatusBadRequest, curatorPage{Error: "A discarded entry is not researched."})
		return
	}
	if err == nil {
		_, err = s.Store.QueueResearch(r.Context(), id)
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		s.notFound(w, r)
		return
	case errors.Is(err, store.ErrAlreadyKnown):
		s.renderEditEntry(w, r, id, http.StatusBadRequest, curatorPage{Error: "The entry is being researched already."})
		return
	case err != nil:
		s.internalError(w, err)
		return
	}
	if s.Finding {
		if _, err := s.Store.QueueSearchRun(r.Context(), store.SearchFind, id); err != nil && !errors.Is(err, store.ErrAlreadyKnown) {
			s.internalError(w, err)
			return
		}
	}
	s.wakeWorker()
	http.Redirect(w, r, "/curate/entries/"+r.PathValue("id")+"#research", http.StatusSeeOther)
}

// researchSelection researches the entries a curator chose, after showing
// what that can cost.
func (s *server) researchSelection(w http.ResponseWriter, r *http.Request) {
	s.selection(w, r, selection{
		Action: "/curate/research", Verb: "Research", Start: "Start research", Back: "/curate/health#unverified-heading",
		Each: s.ResearchCost, Unit: "entry",
		Queue: func(r *http.Request, entry store.Entry, _ string) error {
			if _, err := s.Store.QueueResearch(r.Context(), entry.ID); err != nil && !errors.Is(err, store.ErrAlreadyKnown) {
				return err
			}
			if s.Finding {
				if _, err := s.Store.QueueSearchRun(r.Context(), store.SearchFind, entry.ID); err != nil && !errors.Is(err, store.ErrAlreadyKnown) {
					return err
				}
			}
			return nil
		},
	})
}

// draftPosts drafts the posts of the entries a curator chose, after
// showing what that can cost.
func (s *server) draftPosts(w http.ResponseWriter, r *http.Request) {
	s.selection(w, r, selection{
		Action: "/curate/post-drafts", Verb: "Draft posts for", Start: "Draft posts", Back: "/curate/entries",
		Each: s.PostCost, Unit: "entry", Instruction: true,
		Queue: func(r *http.Request, entry store.Entry, instruction string) error {
			if _, err := s.Store.QueuePostDraft(r.Context(), entry.ID, instruction); err != nil && !errors.Is(err, store.ErrAlreadyKnown) {
				return err
			}
			return nil
		},
	})
}

// selection is paid work on entries a curator chose.
type selection struct {
	Action string // where the choice is posted
	Verb   string // what is done, before "3 entries"
	Start  string // the button that starts it
	Back   string // where the curator goes after
	// Each is the most the work on one Unit can cost: on an entry, or,
	// with Units, on each of the units Units counts in an entry, such as
	// its links.
	Each  int64
	Unit  string
	Units func(r *http.Request, entry store.Entry) (int, error)
	// Instruction says the work takes a curator's instruction.
	Instruction bool
	// Changed says the work is only on what changed; it is posted on.
	Changed bool
	Queue   func(r *http.Request, entry store.Entry, instruction string) error
}

// selection shows what work on the chosen entries can cost, and starts it
// once the curator confirms.
func (s *server) selection(w http.ResponseWriter, r *http.Request, work selection) {
	if !s.Researching {
		s.notFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "The form could not be read.", http.StatusBadRequest)
		return
	}
	instruction, err := text(r, "instruction", maxInstruction, "The instruction")
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	page := curatorPage{Selection: &work, Instruction: instruction}
	for _, raw := range r.PostForm["entry"] {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			continue
		}
		entry, err := s.Store.Entry(r.Context(), id)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			s.internalError(w, err)
			return
		}
		if !entry.IsDiscarded() {
			page.Selected = append(page.Selected, entry)
		}
	}
	units := len(page.Selected)
	if work.Units != nil {
		units = 0
		for _, entry := range page.Selected {
			n, err := work.Units(r, entry)
			if err != nil {
				s.internalError(w, err)
				return
			}
			units += n
		}
	}
	if units == 0 {
		http.Redirect(w, r, work.Back, http.StatusSeeOther)
		return
	}
	if r.PostFormValue("confirm") != "yes" {
		spent, err := s.Store.MonthSpent(r.Context(), store.CurationPurposes...)
		if err != nil {
			s.internalError(w, err)
			return
		}
		cost := work.Each * int64(units)
		page.SelectionCost = draft.FormatMoney(cost, s.Currency)
		page.EachCost = draft.FormatMoney(work.Each, s.Currency)
		page.CurationSpent = draft.FormatMoney(spent, s.Currency)
		page.CurationBudget = draft.FormatMoney(s.CurationBudget, s.Currency)
		page.OverBudget = spent+cost > s.CurationBudget
		s.renderCurator(w, r, http.StatusOK, "selection", page)
		return
	}
	for _, entry := range page.Selected {
		if err := work.Queue(r, entry, instruction); err != nil {
			s.internalError(w, err)
			return
		}
	}
	s.wakeWorker()
	http.Redirect(w, r, work.Back, http.StatusSeeOther)
}

// maxInstruction bounds what a curator asks of a post draft.
const maxInstruction = 500

// draftPost has the model draft an entry's post.
func (s *server) draftPost(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok || !s.Researching {
		s.notFound(w, r)
		return
	}
	instruction, err := text(r, "instruction", maxInstruction, "The instruction")
	if err == nil {
		_, err = s.Store.QueuePostDraft(r.Context(), id, instruction)
	}
	var mistake formError
	switch {
	case errors.As(err, &mistake):
		s.renderEditEntry(w, r, id, http.StatusBadRequest, curatorPage{Error: string(mistake)})
		return
	case errors.Is(err, store.ErrNotFound):
		s.notFound(w, r)
		return
	case errors.Is(err, store.ErrAlreadyKnown):
		s.renderEditEntry(w, r, id, http.StatusBadRequest, curatorPage{Error: "The post is being drafted already."})
		return
	case err != nil:
		s.internalError(w, err)
		return
	}
	s.wakeWorker()
	http.Redirect(w, r, "/curate/entries/"+r.PathValue("id")+"#post-draft", http.StatusSeeOther)
}

// approvePostDraft makes a draft its entry's post.
func (s *server) approvePostDraft(w http.ResponseWriter, r *http.Request) {
	s.reviewPostDraft(w, r, s.Store.ApprovePostDraft)
}

// rejectPostDraft sets a draft aside.
func (s *server) rejectPostDraft(w http.ResponseWriter, r *http.Request) {
	s.reviewPostDraft(w, r, s.Store.RejectPostDraft)
}

func (s *server) reviewPostDraft(w http.ResponseWriter, r *http.Request, review func(context.Context, int64) error) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	d, err := s.Store.PostDraftByID(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		s.notFound(w, r)
		return
	}
	if err != nil {
		s.internalError(w, err)
		return
	}
	err = review(r.Context(), id)
	switch {
	case errors.Is(err, store.ErrPostChanged):
		s.renderEditEntry(w, r, d.EntryID, http.StatusConflict, curatorPage{
			Error: "The post changed since this draft was made. Draft it again, or reject the draft."})
		return
	case errors.Is(err, store.ErrNotPending):
		s.renderEditEntry(w, r, d.EntryID, http.StatusBadRequest, curatorPage{Error: "The draft was reviewed already."})
		return
	case err != nil:
		s.internalError(w, err)
		return
	}
	http.Redirect(w, r, "/curate/entries/"+strconv.FormatInt(d.EntryID, 10)+"#post-draft", http.StatusSeeOther)
}

// applyCorrections applies the corrections a curator chose from research
// to its entry.
func (s *server) applyCorrections(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	research, err := s.Store.ResearchByID(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		s.notFound(w, r)
		return
	}
	if err != nil {
		s.internalError(w, err)
		return
	}
	entry, err := s.Store.Entry(r.Context(), research.EntryID)
	if err != nil {
		s.internalError(w, err)
		return
	}
	if err := r.ParseForm(); err != nil {
		s.renderEditEntry(w, r, entry.ID, http.StatusBadRequest, curatorPage{Error: "The form could not be read."})
		return
	}
	chosen := r.PostForm["field"]
	in := store.EntryInput{Slug: entry.Slug, Title: entry.Title, Type: entry.Type, Year: entry.Year, Post: entry.Post, Aliases: entry.Aliases}
	applied := 0
	for _, c := range research.Corrections {
		if !slices.Contains(chosen, c.Field) {
			continue
		}
		switch c.Field {
		case "title":
			in.Title = c.Value
		case "type":
			in.Type = c.Value
		case "year":
			year, err := strconv.Atoi(c.Value)
			if err != nil {
				continue
			}
			in.Year = year
		}
		applied++
	}
	if applied == 0 {
		s.renderEditEntry(w, r, entry.ID, http.StatusBadRequest, curatorPage{Error: "Choose the corrections to apply."})
		return
	}
	if err := s.Store.UpdateEntry(r.Context(), entry.ID, in); err != nil {
		s.internalError(w, err)
		return
	}
	if err := s.Store.MarkCorrectionsApplied(r.Context(), research.ID); err != nil {
		s.internalError(w, err)
		return
	}
	http.Redirect(w, r, "/curate/entries/"+strconv.FormatInt(entry.ID, 10)+"#research", http.StatusSeeOther)
}

// showResearch shows one précis of an entry, such as an older one.
func (s *server) showResearch(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	research, err := s.Store.ResearchByID(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		s.notFound(w, r)
		return
	}
	if err != nil {
		s.internalError(w, err)
		return
	}
	entry, err := s.Store.Entry(r.Context(), research.EntryID)
	if err != nil {
		s.internalError(w, err)
		return
	}
	s.renderCurator(w, r, http.StatusOK, "research", curatorPage{Entry: entry, Research: []store.Research{research}})
}

// fillResearch puts an entry's research, and what curation may still
// spend, on its page.
func (s *server) fillResearch(r *http.Request, page *curatorPage) error {
	if !s.Researching {
		return nil
	}
	page.Researching = true
	var err error
	if page.Research, err = s.Store.EntryResearch(r.Context(), page.Entry.ID); err != nil {
		return err
	}
	spent, err := s.Store.MonthSpent(r.Context(), store.CurationPurposes...)
	if err != nil {
		return err
	}
	page.CurationSpent = draft.FormatMoney(spent, s.Currency)
	page.CurationBudget = draft.FormatMoney(s.CurationBudget, s.Currency)
	page.ResearchCost = draft.FormatMoney(s.ResearchCost, s.Currency)
	page.PostCost = draft.FormatMoney(s.PostCost, s.Currency)
	page.AnnotationCost = draft.FormatMoney(s.AnnotationCost, s.Currency)
	d, ok, err := s.Store.OpenPostDraft(r.Context(), page.Entry.ID)
	if err != nil {
		return err
	}
	if ok {
		page.PostDraft = &d
		if d.State == "ready" {
			page.PostDiff = textdiff.Diff(d.BasePost, d.Post)
			page.PostOutdated = d.BasePost != page.Entry.Post
		}
	}
	return nil
}

// citation is a page number in a précis, such as [2].
var citation = regexp.MustCompile(`\[(\d+)\]`)

// renderPrecis renders a précis, linking each citation to the page it
// cites in the list of pages read.
func renderPrecis(research store.Research) template.HTML {
	text := research.Precis
	var b strings.Builder
	last := 0
	for _, m := range citation.FindAllStringSubmatchIndex(text, -1) {
		n, err := strconv.Atoi(text[m[2]:m[3]])
		linked := strings.HasPrefix(text[m[1]:], "(") || (m[0] > 0 && text[m[0]-1] == '[')
		if err != nil || n < 1 || n > len(research.Sources) || linked {
			continue
		}
		b.WriteString(text[last:m[0]])
		fmt.Fprintf(&b, "[\\[%d\\]](#source-%d-%d)", n, research.ID, n)
		last = m[1]
	}
	b.WriteString(text[last:])
	return renderMarkdown(b.String())
}

// workStatus says what research found the work's state to be.
func workStatus(status string) string {
	switch status {
	case "built":
		return "built"
	case "demolished":
		return "demolished"
	case "unbuilt":
		return "never built"
	default:
		return "not clear from the pages"
	}
}

// currentValue is what an entry has in the field a correction changes.
func currentValue(entry store.Entry, field string) string {
	switch field {
	case "title":
		return entry.Title
	case "type":
		return entry.Type
	case "year":
		if entry.Year != 0 {
			return strconv.Itoa(entry.Year)
		}
	}
	return ""
}
