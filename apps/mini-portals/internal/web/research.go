package web

import (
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

// researchSelection researches the entries a curator chose. It first shows
// what that can cost, and starts once the curator confirms.
func (s *server) researchSelection(w http.ResponseWriter, r *http.Request) {
	if !s.Researching {
		s.notFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "The form could not be read.", http.StatusBadRequest)
		return
	}
	var page curatorPage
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
	if len(page.Selected) == 0 {
		http.Redirect(w, r, "/curate/health#unverified-heading", http.StatusSeeOther)
		return
	}
	if r.PostFormValue("confirm") != "yes" {
		spent, err := s.Store.MonthSpent(r.Context(), store.CurationPurposes...)
		if err != nil {
			s.internalError(w, err)
			return
		}
		cost := s.ResearchCost * int64(len(page.Selected))
		page.Researching = true
		page.SelectionCost = draft.FormatMoney(cost, s.Currency)
		page.ResearchCost = draft.FormatMoney(s.ResearchCost, s.Currency)
		page.CurationSpent = draft.FormatMoney(spent, s.Currency)
		page.CurationBudget = draft.FormatMoney(s.CurationBudget, s.Currency)
		page.OverBudget = spent+cost > s.CurationBudget
		s.renderCurator(w, r, http.StatusOK, "research-selection", page)
		return
	}
	for _, entry := range page.Selected {
		if _, err := s.Store.QueueResearch(r.Context(), entry.ID); err != nil && !errors.Is(err, store.ErrAlreadyKnown) {
			s.internalError(w, err)
			return
		}
		if s.Finding {
			if _, err := s.Store.QueueSearchRun(r.Context(), store.SearchFind, entry.ID); err != nil && !errors.Is(err, store.ErrAlreadyKnown) {
				s.internalError(w, err)
				return
			}
		}
	}
	s.wakeWorker()
	http.Redirect(w, r, "/curate/health#unverified-heading", http.StatusSeeOther)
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
