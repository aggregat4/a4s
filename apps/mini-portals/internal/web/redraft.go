package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/textdiff"
)

// linkReview is what a curator reviews on a link: whether its page
// changed since its annotation was drafted, and its redraft.
type linkReview struct {
	Changed bool
	Draft   *store.AnnotationDraft
	// Diff is how a ready redraft differs from the annotation it was made
	// against; Outdated says the annotation changed since.
	Diff     []textdiff.Part
	Outdated bool
}

// changedEntry is an entry with links whose pages changed.
type changedEntry struct {
	ID    int64
	Title string
	Links []store.ChangedLink
}

// byEntry groups changed links, which come by entry, by their entry.
func byEntry(links []store.ChangedLink) []changedEntry {
	var entries []changedEntry
	for _, l := range links {
		if n := len(entries); n == 0 || entries[n-1].ID != l.EntryID {
			entries = append(entries, changedEntry{ID: l.EntryID, Title: l.EntryTitle})
		}
		entries[len(entries)-1].Links = append(entries[len(entries)-1].Links, l)
	}
	return entries
}

// fillRedrafts puts on an entry's page which of its links' pages changed,
// and its redrafts.
func (s *server) fillRedrafts(r *http.Request, page *curatorPage) error {
	changed, err := s.Store.ChangedLinks(r.Context(), page.Entry.ID)
	if err != nil {
		return err
	}
	page.LinkReviews = map[int64]*linkReview{}
	review := func(id int64) *linkReview {
		if page.LinkReviews[id] == nil {
			page.LinkReviews[id] = &linkReview{}
		}
		return page.LinkReviews[id]
	}
	for _, l := range changed {
		if l.Annotation {
			review(l.ResourceID).Changed = true
		}
		if l.Post {
			page.PostSourcesChanged = append(page.PostSourcesChanged, l)
		}
	}
	if !s.Researching {
		return nil
	}
	drafts, err := s.Store.OpenAnnotationDrafts(r.Context(), page.Entry.ID)
	if err != nil {
		return err
	}
	annotations := map[int64]string{}
	for _, res := range page.Resources {
		annotations[res.ID] = res.Annotation
	}
	for id, d := range drafts {
		lr := review(id)
		lr.Draft = d
		if d.State == "ready" {
			lr.Diff = textdiff.Diff(d.BaseAnnotation, d.Annotation)
			lr.Outdated = d.BaseAnnotation != annotations[id]
		}
	}
	return nil
}

// redraftAnnotation has the model redraft one link's annotation.
func (s *server) redraftAnnotation(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok || !s.Researching {
		s.notFound(w, r)
		return
	}
	link, err := s.Store.Resource(r.Context(), id)
	if err == nil {
		_, err = s.Store.QueueAnnotationDraft(r.Context(), id)
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		s.notFound(w, r)
		return
	case errors.Is(err, store.ErrAlreadyKnown):
		s.renderEditEntry(w, r, link.EntryID, http.StatusBadRequest, curatorPage{Error: "The annotation is being redrafted already."})
		return
	case err != nil:
		s.internalError(w, err)
		return
	}
	s.wakeWorker()
	http.Redirect(w, r, linkAnchor(link), http.StatusSeeOther)
}

// redraftAnnotations redrafts the annotations of the entries a curator
// chose, after showing what that can cost: of all their links, or, from
// the health page, of those whose pages changed.
func (s *server) redraftAnnotations(w http.ResponseWriter, r *http.Request) {
	changed := r.PostFormValue("changed") == "yes"
	links := func(r *http.Request, entry store.Entry) ([]int64, error) {
		var ids []int64
		if changed {
			all, err := s.Store.ChangedLinks(r.Context(), entry.ID)
			for _, l := range all {
				if l.Annotation {
					ids = append(ids, l.ResourceID)
				}
			}
			return ids, err
		}
		all, err := s.Store.Resources(r.Context(), entry.ID)
		for _, l := range all {
			ids = append(ids, l.ID)
		}
		return ids, err
	}
	back := "/curate/entries"
	if changed {
		back = "/curate/health#changed-heading"
	}
	s.selection(w, r, selection{
		Action: "/curate/annotation-drafts", Verb: "Redraft the annotations of", Start: "Redraft annotations", Back: back,
		Each: s.AnnotationCost, Unit: "link", Changed: changed,
		Units: func(r *http.Request, entry store.Entry) (int, error) {
			ids, err := links(r, entry)
			return len(ids), err
		},
		Queue: func(r *http.Request, entry store.Entry, _ string) error {
			ids, err := links(r, entry)
			if err != nil {
				return err
			}
			for _, id := range ids {
				if _, err := s.Store.QueueAnnotationDraft(r.Context(), id); err != nil && !errors.Is(err, store.ErrAlreadyKnown) {
					return err
				}
			}
			return nil
		},
	})
}

// keepAnnotation records that a link's annotation still holds for its
// changed page.
func (s *server) keepAnnotation(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	link, err := s.Store.Resource(r.Context(), id)
	if err == nil {
		err = s.Store.KeepAnnotation(r.Context(), id)
	}
	if errors.Is(err, store.ErrNotFound) {
		s.notFound(w, r)
		return
	}
	if err != nil {
		s.internalError(w, err)
		return
	}
	http.Redirect(w, r, linkAnchor(link), http.StatusSeeOther)
}

// keepPost records that an entry's post still holds for its links'
// changed pages.
func (s *server) keepPost(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	if _, err := s.Store.Entry(r.Context(), id); errors.Is(err, store.ErrNotFound) {
		s.notFound(w, r)
		return
	} else if err != nil {
		s.internalError(w, err)
		return
	}
	if err := s.Store.KeepPost(r.Context(), id); err != nil {
		s.internalError(w, err)
		return
	}
	http.Redirect(w, r, "/curate/entries/"+strconv.FormatInt(id, 10)+"#post-draft", http.StatusSeeOther)
}

// approveAnnotationDraft makes a redraft its link's annotation.
func (s *server) approveAnnotationDraft(w http.ResponseWriter, r *http.Request) {
	s.reviewAnnotationDraft(w, r, s.Store.ApproveAnnotationDraft)
}

// rejectAnnotationDraft sets a redraft aside.
func (s *server) rejectAnnotationDraft(w http.ResponseWriter, r *http.Request) {
	s.reviewAnnotationDraft(w, r, s.Store.RejectAnnotationDraft)
}

func (s *server) reviewAnnotationDraft(w http.ResponseWriter, r *http.Request, review func(context.Context, int64) error) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	d, err := s.Store.AnnotationDraftByID(r.Context(), id)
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
	case errors.Is(err, store.ErrAnnotationChanged):
		s.renderEditEntry(w, r, d.EntryID, http.StatusConflict, curatorPage{
			Error: "The annotation changed since this redraft was made. Redraft it again, or reject the redraft."})
		return
	case errors.Is(err, store.ErrNotPending):
		s.renderEditEntry(w, r, d.EntryID, http.StatusBadRequest, curatorPage{Error: "The redraft was reviewed already."})
		return
	case err != nil:
		s.internalError(w, err)
		return
	}
	http.Redirect(w, r, "/curate/entries/"+strconv.FormatInt(d.EntryID, 10)+"#link-"+strconv.FormatInt(d.ResourceID, 10),
		http.StatusSeeOther)
}

// linkAnchor is where a link is on its entry's page.
func linkAnchor(link store.Resource) string {
	return "/curate/entries/" + strconv.FormatInt(link.EntryID, 10) + "#link-" + strconv.FormatInt(link.ID, 10)
}
