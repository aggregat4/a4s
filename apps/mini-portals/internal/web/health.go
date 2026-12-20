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
	if page.Unverified, err = s.Store.UnverifiedEntries(r.Context()); err != nil {
		s.internalError(w, err)
		return
	}
	if s.Researching {
		page.Researching = true
		if page.LatestResearch, err = s.Store.LatestResearch(r.Context()); err != nil {
			s.internalError(w, err)
			return
		}
	}
	if page.Duplicates, err = s.Store.Duplicates(r.Context()); err != nil {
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
	changed, err := s.Store.ChangedLinks(r.Context(), 0)
	if err != nil {
		s.internalError(w, err)
		return
	}
	page.Changed = byEntry(changed)
	if s.Researching {
		if page.Waiting, err = s.Store.DraftsToReview(r.Context()); err != nil {
			s.internalError(w, err)
			return
		}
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
	err := s.Store.RestoreEntry(r.Context(), id)
	if errors.Is(err, store.ErrMerged) {
		err = formError("A merged entry is part of " + s.mergedInto(r, id) + " now and cannot be restored.")
	}
	s.afterEntryChange(w, r, id, err, "The entry is not discarded.", "")
}

// verifyEntry records that a curator confirmed the entry.
func (s *server) verifyEntry(w http.ResponseWriter, r *http.Request) { s.setVerified(w, r, true) }

// unverifyEntry takes that back.
func (s *server) unverifyEntry(w http.ResponseWriter, r *http.Request) { s.setVerified(w, r, false) }

func (s *server) setVerified(w http.ResponseWriter, r *http.Request, verified bool) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	err := s.Store.VerifyEntry(r.Context(), id, verified)
	if errors.Is(err, store.ErrNotFound) {
		s.notFound(w, r)
		return
	}
	if err != nil {
		s.internalError(w, err)
		return
	}
	http.Redirect(w, r, "/curate/entries/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
}

// mergedInto names the entry an entry was merged into.
func (s *server) mergedInto(r *http.Request, id int64) string {
	entry, err := s.Store.Entry(r.Context(), id)
	if err != nil {
		return "another entry"
	}
	into, err := s.Store.Entry(r.Context(), entry.MergedInto)
	if err != nil {
		return "another entry"
	}
	return into.Title
}

// mergeEntry makes the entry part of another, and leads its address there.
func (s *server) mergeEntry(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	into, err := strconv.ParseInt(r.PostFormValue("into"), 10, 64)
	switch {
	case err != nil:
		err = formError("Choose the entry to merge into.")
	case into == id:
		err = formError("An entry cannot be merged into itself.")
	default:
		err = s.Store.MergeEntry(r.Context(), id, into)
		if errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrNotPending) {
			err = formError("Both entries must be in the catalog.")
		}
	}
	if err != nil {
		s.handleFormError(w, err, func(message string) {
			s.renderEditEntry(w, r, id, http.StatusBadRequest, curatorPage{Error: message})
		})
		return
	}
	http.Redirect(w, r, "/curate/entries/"+strconv.FormatInt(into, 10), http.StatusSeeOther)
}

// markDistinct records that two entries sharing a name are not the same.
func (s *server) markDistinct(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	other, err := strconv.ParseInt(r.PostFormValue("from"), 10, 64)
	if !ok || err != nil || other == id {
		s.notFound(w, r)
		return
	}
	if err := s.Store.MarkDistinct(r.Context(), id, other); errors.Is(err, store.ErrNotFound) {
		s.notFound(w, r)
		return
	} else if err != nil {
		s.internalError(w, err)
		return
	}
	http.Redirect(w, r, "/curate/health", http.StatusSeeOther)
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
