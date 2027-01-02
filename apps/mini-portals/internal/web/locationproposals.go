package web

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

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
	// Mistakes in them were reported when they were sent.
	corrected, _ := formCorrections(r)
	for i := range page.LocationProposals {
		if l, ok := corrected[page.LocationProposals[i].ID]; ok {
			page.LocationProposals[i].Corrected = &l
		}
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
		page.Map = s.curatorMap()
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

// correctedField is the field with the point a curator moved a suggested
// location to, followed by the proposal's id. It is empty when not moved.
const correctedField = "corrected-"

// formCorrections reads the moved locations, by proposal, from a form or an
// address. It returns those it can read, and the first mistake.
func formCorrections(r *http.Request) (map[int64]store.Location, error) {
	if err := r.ParseForm(); err != nil {
		return nil, err
	}
	corrected := make(map[int64]store.Location)
	var mistake error
	for field, values := range r.Form {
		raw, ok := strings.CutPrefix(field, correctedField)
		if !ok || values[0] == "" {
			continue
		}
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			mistake = formError("The form could not be read.")
			continue
		}
		location, err := parseLocation(values[0])
		if err != nil {
			mistake = err
			continue
		}
		corrected[id] = location
	}
	return corrected, mistake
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
	var corrected map[int64]store.Location
	if err == nil {
		corrected, err = formCorrections(r)
	}
	if err == nil {
		err = s.Store.ApproveLocationProposals(r.Context(), ids, corrected)
	}
	s.afterLocationReview(w, r, ids, err)
}

func (s *server) rejectLocation(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	s.afterLocationReview(w, r, []int64{id}, s.Store.RejectLocationProposal(r.Context(), id))
}

// afterLocationReview returns to the list. The locations that were moved but
// not reviewed yet stay moved: the address of the list has them.
func (s *server) afterLocationReview(w http.ResponseWriter, r *http.Request, reviewed []int64, err error) {
	if errors.Is(err, store.ErrNotPending) {
		err = formError("Some of these locations no longer wait for review; nothing was changed.")
	}
	if err != nil {
		s.handleFormError(w, err, func(message string) {
			s.renderLocations(w, r, http.StatusBadRequest, curatorPage{Error: message})
		})
		return
	}
	corrected, _ := formCorrections(r)
	for _, id := range reviewed {
		delete(corrected, id)
	}
	list := url.URL{Path: "/curate/locations"}
	query := url.Values{}
	for id, l := range corrected {
		query.Set(correctedField+strconv.FormatInt(id, 10), coordinates(l))
	}
	list.RawQuery = query.Encode()
	http.Redirect(w, r, list.String(), http.StatusSeeOther)
}
