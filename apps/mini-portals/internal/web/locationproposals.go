package web

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
)

// showLocations lists the suggested locations and the entries without one,
// and offers to look locations up.
func (s *server) showLocations(w http.ResponseWriter, r *http.Request) {
	s.renderLocations(w, r, http.StatusOK, curatorPage{})
}

func (s *server) renderLocations(w http.ResponseWriter, r *http.Request, status int, page curatorPage) {
	var err error
	if page.LocationProposals, err = s.Store.PendingLocationProposals(r.Context()); err != nil {
		s.internalError(w, err)
		return
	}
	if page.Unlocated, err = s.Store.EntriesWithoutLocation(r.Context()); err != nil {
		s.internalError(w, err)
		return
	}
	page.Seeding = s.Seeding
	if s.Seeding {
		run, ok, err := s.Store.LatestSeedRun(r.Context(), store.SeedLocations)
		if err != nil {
			s.internalError(w, err)
			return
		}
		if ok {
			page.SeedRun = &run
		}
	}
	if len(page.LocationProposals) > 0 {
		page.Map = s.pageMap(reviewZoom)
	}
	s.withMap(w, r, page.Map, func(w http.ResponseWriter) { s.renderCurator(w, r, status, "locations", page) })
}

// findLocations queues a run that looks up the missing locations.
func (s *server) findLocations(w http.ResponseWriter, r *http.Request) {
	if !s.Seeding {
		s.notFound(w, r)
		return
	}
	if _, err := s.Store.QueueSeed(r.Context(), store.SeedLocations); err != nil {
		if errors.Is(err, store.ErrAlreadyKnown) {
			s.renderLocations(w, r, http.StatusBadRequest, curatorPage{Error: "The locations are being looked up already."})
			return
		}
		s.internalError(w, err)
		return
	}
	s.wakeWorker()
	http.Redirect(w, r, "/curate/locations", http.StatusSeeOther)
}

// approveLocations adds the suggested locations a curator checked.
func (s *server) approveLocations(w http.ResponseWriter, r *http.Request) {
	var ids []int64
	err := r.ParseForm()
	if err == nil {
		for _, raw := range r.PostForm["location"] {
			id, parseErr := strconv.ParseInt(raw, 10, 64)
			if parseErr != nil {
				err = formError("The form could not be read.")
				break
			}
			ids = append(ids, id)
		}
	}
	if err == nil && len(ids) == 0 {
		err = formError("Check the locations to add.")
	}
	if err == nil {
		err = s.Store.ApproveLocationProposals(r.Context(), ids)
	}
	s.afterLocationReview(w, r, err)
}

func (s *server) rejectLocation(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	s.afterLocationReview(w, r, s.Store.RejectLocationProposal(r.Context(), id))
}

func (s *server) afterLocationReview(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrNotPending) {
		err = formError("Some of these locations no longer wait for review; nothing was changed.")
	}
	if err != nil {
		s.handleFormError(w, err, func(message string) {
			s.renderLocations(w, r, http.StatusBadRequest, curatorPage{Error: message})
		})
		return
	}
	http.Redirect(w, r, "/curate/locations", http.StatusSeeOther)
}
