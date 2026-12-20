package web

import "net/http"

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
	s.renderCurator(w, r, http.StatusOK, "health", page)
}
