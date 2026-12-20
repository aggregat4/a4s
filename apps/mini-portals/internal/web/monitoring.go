package web

import (
	"errors"
	"net/http"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/draft"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
)

// searchRunsShown is how many monitoring runs the monitoring page lists.
const searchRunsShown = 10

// unreadableShown is how many unreadable found pages it lists.
const unreadableShown = 20

// showMonitoring shows what the portal looks at, its latest runs and what
// they spent.
func (s *server) showMonitoring(w http.ResponseWriter, r *http.Request) {
	s.renderMonitoring(w, r, http.StatusOK, curatorPage{})
}

func (s *server) renderMonitoring(w http.ResponseWriter, r *http.Request, status int, page curatorPage) {
	if s.Monitoring == nil {
		s.notFound(w, r)
		return
	}
	var err error
	if page.SearchRuns, err = s.Store.SearchRuns(r.Context(), store.SearchMonitor, 0, searchRunsShown); err != nil {
		s.internalError(w, err)
		return
	}
	page.SkipSites = s.SkipSites
	if page.UnreadablePages, err = s.Store.UnreadablePages(r.Context(), unreadableShown); err != nil {
		s.internalError(w, err)
		return
	}
	spent, err := s.Store.MonthSpent(r.Context(), store.MonitoringPurposes...)
	if err != nil {
		s.internalError(w, err)
		return
	}
	page.MonitorSpent = draft.FormatMoney(spent, s.Currency)
	page.MonitorBudget = draft.FormatMoney(s.MonitoringBudget, s.Currency)
	s.renderCurator(w, r, status, "monitoring", page)
}

// monitorNow runs monitoring without waiting for its time.
func (s *server) monitorNow(w http.ResponseWriter, r *http.Request) {
	if s.Monitoring == nil {
		s.notFound(w, r)
		return
	}
	if _, err := s.Store.QueueSearchRun(r.Context(), store.SearchMonitor, 0); err != nil {
		if errors.Is(err, store.ErrAlreadyKnown) {
			s.renderMonitoring(w, r, http.StatusBadRequest, curatorPage{Error: "The portal is looking already."})
			return
		}
		s.internalError(w, err)
		return
	}
	s.wakeWorker()
	http.Redirect(w, r, "/curate/monitoring", http.StatusSeeOther)
}

// findSources searches for an entry's names.
func (s *server) findSources(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok || !s.Finding {
		s.notFound(w, r)
		return
	}
	entry, err := s.Store.Entry(r.Context(), id)
	if err == nil && entry.IsDiscarded() {
		s.renderEditEntry(w, r, id, http.StatusBadRequest, curatorPage{Error: "A discarded entry is not searched for."})
		return
	}
	if err == nil {
		_, err = s.Store.QueueSearchRun(r.Context(), store.SearchFind, id)
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		s.notFound(w, r)
		return
	case errors.Is(err, store.ErrAlreadyKnown):
		s.renderEditEntry(w, r, id, http.StatusBadRequest, curatorPage{Error: "The portal is looking for this entry's sources already."})
		return
	case err != nil:
		s.internalError(w, err)
		return
	}
	s.wakeWorker()
	http.Redirect(w, r, "/curate/entries/"+r.PathValue("id")+"#sources", http.StatusSeeOther)
}
