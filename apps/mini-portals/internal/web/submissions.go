package web

import (
	"context"
	"errors"
	"html/template"
	"net/http"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/draft"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/submit"
)

// bookmarklet opens the submit page for the page the curator is on. It is
// dragged to the bookmarks bar; the portal's own pages run no scripts.
func (s *server) bookmarklet() template.URL {
	return template.URL("javascript:location.href=" + //nolint:gosec // a fixed script with the portal's own address
		"'" + template.JSEscapeString(s.BaseURL) + "/curate/submit?url='+encodeURIComponent(location.href)")
}

// inboxExtras fills in what the inbox shows besides proposals: the
// submissions under way and this month's spending.
func (s *server) inboxExtras(r *http.Request, page *curatorPage) error {
	var err error
	if page.Submissions, err = s.Store.OpenSubmissions(r.Context()); err != nil {
		return err
	}
	page.Drafting = s.Drafting
	page.Bookmarklet = s.bookmarklet()
	if s.Drafting {
		spent, err := s.Store.MonthSpent(r.Context())
		if err != nil {
			return err
		}
		page.Spent = draft.FormatMoney(spent, s.Currency)
		page.Budget = draft.FormatMoney(s.MonthlyBudget, s.Currency)
	}
	return nil
}

// showSubmit asks the curator to confirm a URL to submit, as the
// bookmarklet opens it.
func (s *server) showSubmit(w http.ResponseWriter, r *http.Request) {
	s.renderInbox(w, r, http.StatusOK, curatorPage{SubmitURL: r.URL.Query().Get("url")})
}

func (s *server) submitURL(w http.ResponseWriter, r *http.Request) {
	raw, err := requiredURL(r, "url", "The address")
	var normalized string
	if err == nil {
		normalized, err = submit.Normalize(raw)
	}
	if err == nil {
		_, err = s.Store.Submit(r.Context(), normalized)
		if errors.Is(err, store.ErrAlreadyKnown) {
			err = formError("This address was already reviewed, or waits for review.")
		}
	}
	if err != nil {
		s.handleFormError(w, err, func(message string) {
			s.renderInbox(w, r, http.StatusBadRequest, curatorPage{Error: message, SubmitURL: r.PostFormValue("url")})
		})
		return
	}
	s.wakeWorker()
	http.Redirect(w, r, "/curate", http.StatusSeeOther)
}

func (s *server) retrySubmission(w http.ResponseWriter, r *http.Request) {
	s.changeSubmission(w, r, s.Store.RetrySubmission)
}

func (s *server) dismissSubmission(w http.ResponseWriter, r *http.Request) {
	s.changeSubmission(w, r, s.Store.DismissSubmission)
}

// changeSubmission retries or dismisses a failed submission.
func (s *server) changeSubmission(w http.ResponseWriter, r *http.Request, change func(context.Context, int64) error) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	err := change(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		err = formError("The submission is no longer waiting for that.")
	}
	if err != nil {
		s.handleFormError(w, err, func(message string) {
			s.renderInbox(w, r, http.StatusBadRequest, curatorPage{Error: message})
		})
		return
	}
	s.wakeWorker()
	http.Redirect(w, r, "/curate", http.StatusSeeOther)
}

func (s *server) wakeWorker() {
	if s.Wake == nil {
		return
	}
	select {
	case s.Wake <- struct{}{}:
	default: // the worker will look anyway
	}
}
