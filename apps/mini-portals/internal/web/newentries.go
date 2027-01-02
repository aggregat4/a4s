package web

import (
	"errors"
	"net/http"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/commons"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
)

// showNewEntries lists the proposed entries, and offers seeding.
func (s *server) showNewEntries(w http.ResponseWriter, r *http.Request) {
	s.renderNewEntries(w, r, http.StatusOK, curatorPage{})
}

func (s *server) renderNewEntries(w http.ResponseWriter, r *http.Request, status int, page curatorPage) {
	var err error
	if page.EntryProposals, err = s.Store.PendingEntryProposals(r.Context()); err != nil {
		s.internalError(w, err)
		return
	}
	entries, err := s.Store.Entries(r.Context())
	if err != nil {
		s.internalError(w, err)
		return
	}
	page.Types = types(entries)
	for _, p := range page.EntryProposals {
		page.Types = appendType(page.Types, p.Type)
	}
	page.SameName = sameNames(page.EntryProposals, entries)
	page.Seeding = s.Seeding
	if s.Seeding {
		run, ok, err := s.Store.LatestSeedRun(r.Context(), store.SeedWorks)
		if err != nil {
			s.internalError(w, err)
			return
		}
		if ok {
			page.SeedRun = &run
		}
	}
	if s.CommonsCategory != "" {
		page.CommonsURL = commons.CategoryURL(s.CommonsCategory)
		run, ok, err := s.Store.LatestSeedRun(r.Context(), store.SeedCommons)
		if err != nil {
			s.internalError(w, err)
			return
		}
		if ok {
			page.CommonsRun = &run
		}
	}
	s.renderCurator(w, r, status, "new-entries", page)
}

func appendType(types []string, t string) []string {
	if t == "" {
		return types
	}
	for _, have := range types {
		if have == t {
			return types
		}
	}
	return append(types, t)
}

// seedCatalog queues a seed run of a kind for the worker, when the portal
// has the source it asks.
func (s *server) seedCatalog(kind string, offered bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !offered {
			s.notFound(w, r)
			return
		}
		if _, err := s.Store.QueueSeed(r.Context(), kind); err != nil {
			if errors.Is(err, store.ErrAlreadyKnown) {
				s.renderNewEntries(w, r, http.StatusBadRequest, curatorPage{Error: "The portal is asking there already."})
				return
			}
			s.internalError(w, err)
			return
		}
		s.wakeWorker()
		http.Redirect(w, r, "/curate/new-entries", http.StatusSeeOther)
	}
}

// approveEntryProposal adds the entry the curator settled on, with its
// first link when one is given.
func (s *server) approveEntryProposal(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	entry, link, err := entryProposalForm(r)
	if err == nil {
		_, err = s.Store.ApproveEntryProposal(r.Context(), id, entry, link, store.ProposalImages{
			Commons: r.PostFormValue("commons_image") != "",
			Page:    r.PostFormValue("page_images") != "",
		})
	}
	switch {
	case errors.Is(err, store.ErrNotFound), errors.Is(err, store.ErrNotPending):
		err = formError("That proposal is no longer waiting for review.")
	case errors.Is(err, store.ErrAlreadyKnown):
		err = formError("An entry for that Wikidata item exists already.")
	}
	if err != nil {
		s.handleFormError(w, err, func(message string) {
			s.renderNewEntries(w, r, http.StatusBadRequest, curatorPage{Error: message})
		})
		return
	}
	s.wakeWorker()
	http.Redirect(w, r, "/curate/new-entries", http.StatusSeeOther)
}

func entryProposalForm(r *http.Request) (store.EntryInput, store.LinkInput, error) {
	entry, err := entryForm(r)
	if err != nil {
		return entry, store.LinkInput{}, err
	}
	var link store.LinkInput
	if raw := r.PostFormValue("url"); raw != "" {
		if link.URL, err = webURL(raw); err != nil {
			return entry, link, formError("The first link is not a web address.")
		}
		if link.Title, err = text(r, "link_title", maxTitle, "The link's title"); err != nil {
			return entry, link, err
		}
		if link.Annotation, err = text(r, "annotation", maxAnnotation, "The annotation"); err != nil {
			return entry, link, err
		}
	}
	return entry, link, nil
}

func (s *server) rejectEntryProposal(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	err := s.Store.RejectEntryProposal(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrNotPending) {
		err = formError("That proposal is no longer waiting for review.")
	}
	if err != nil {
		s.handleFormError(w, err, func(message string) {
			s.renderNewEntries(w, r, http.StatusBadRequest, curatorPage{Error: message})
		})
		return
	}
	http.Redirect(w, r, "/curate/new-entries", http.StatusSeeOther)
}

// sameName is an entry that shares Name with a proposed entry.
type sameName struct {
	Entry store.Entry
	Name  string
}

// sameNames finds, for each proposed entry, an entry in the catalog that
// shares one of its names, so that approving it would add a duplicate.
func sameNames(proposals []store.EntryProposal, entries []store.Entry) map[int64]*sameName {
	byKey := map[string]*sameName{}
	for _, e := range entries {
		for _, name := range append([]string{e.Title}, e.Aliases...) {
			if key := store.NameKey(name); key != "" && byKey[key] == nil {
				byKey[key] = &sameName{Entry: e, Name: name}
			}
		}
	}
	found := map[int64]*sameName{}
	for _, p := range proposals {
		for _, name := range append([]string{p.Title}, p.Aliases...) {
			if match := byKey[store.NameKey(name)]; match != nil {
				found[p.ID] = match
				break
			}
		}
	}
	return found
}
