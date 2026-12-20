package web

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
)

// showHealth shows the catalog's sizes and what in it needs attention.
func (s *server) showHealth(w http.ResponseWriter, r *http.Request) {
	var page curatorPage
	var err error
	if page.Counts, err = s.Store.CatalogCounts(r.Context()); err != nil {
		s.internalError(w, err)
		return
	}
	if page.Unlinked, err = s.Store.EntriesWithoutLinks(r.Context()); err != nil {
		s.internalError(w, err)
		return
	}
	if page.DeadLinks, err = s.Store.DeadLinks(r.Context()); err != nil {
		s.internalError(w, err)
		return
	}
	if page.Discarded, err = s.Store.DiscardedEntries(r.Context()); err != nil {
		s.internalError(w, err)
		return
	}
	s.renderCurator(w, r, http.StatusOK, "health", page)
}

// discardEntry hides an entry from the public site and keeps it, so that
// nothing proposes it again.
func (s *server) discardEntry(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	reason, err := text(r, "reason", maxAnnotation, "The reason")
	if err == nil && reason == "" {
		err = formError("Say why the entry is discarded.")
	}
	if err == nil {
		err = s.Store.DiscardEntry(r.Context(), id, reason)
	}
	s.afterEntryChange(w, r, id, err, "The entry is discarded already.", reason)
}

// restoreEntry puts a discarded entry back in the catalog.
func (s *server) restoreEntry(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	s.afterEntryChange(w, r, id, s.Store.RestoreEntry(r.Context(), id), "The entry is not discarded.", "")
}

// afterEntryChange shows the entry's page again: with the error, or, after
// the change, from a redirect.
func (s *server) afterEntryChange(w http.ResponseWriter, r *http.Request, id int64, err error, notPending, reason string) {
	if errors.Is(err, store.ErrNotFound) {
		s.notFound(w, r)
		return
	}
	if errors.Is(err, store.ErrNotPending) {
		err = formError(notPending)
	}
	if err != nil {
		s.handleFormError(w, err, func(message string) {
			s.renderEditEntry(w, r, id, http.StatusBadRequest, curatorPage{Error: message, DiscardReason: reason})
		})
		return
	}
	http.Redirect(w, r, "/curate/entries/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
}
