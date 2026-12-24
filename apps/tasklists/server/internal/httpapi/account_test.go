package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aggregat4/a4s/pkg/auth/session"
)

func TestSyncRefusesTheListsOfAnotherAccount(t *testing.T) {
	mux := newTestMux(t)
	key := fetchBootstrap(t, mux).DatasetGenerationKey
	requests := map[string]*http.Request{
		"bootstrap": httptest.NewRequest(http.MethodGet, "/sync/bootstrap", nil),
		"pull":      httptest.NewRequest(http.MethodGet, "/sync/pull?clientId=c&since=0&datasetGenerationKey="+key, nil),
		"push": httptest.NewRequest(http.MethodPost, "/sync/push",
			strings.NewReader(`{"clientId":"c","datasetGenerationKey":"`+key+`","ops":[]}`)),
		"reset": httptest.NewRequest(http.MethodPost, "/sync/reset",
			strings.NewReader(`{"clientId":"c","datasetGenerationKey":"new-key","snapshot":"{}"}`)),
	}
	for name, request := range requests {
		t.Run(name, func(t *testing.T) {
			request = request.WithContext(session.ContextWithUserID(request.Context(), "user-1"))
			request.Header.Set(accountHeader, accountID("user-2"))
			recorder := httptest.NewRecorder()
			mux.ServeHTTP(recorder, request)
			if recorder.Code != http.StatusPreconditionFailed {
				t.Fatalf("got status %d, want 412", recorder.Code)
			}
		})
	}
	if got := fetchBootstrap(t, mux).DatasetGenerationKey; got != key {
		t.Fatalf("the lists were replaced: key %q, want %q", got, key)
	}
}

func TestAccountCookieMatchesWhatSyncAccepts(t *testing.T) {
	mux := newTestMux(t)
	handler := WithAccountCookie(true, mux)
	request := httptest.NewRequest(http.MethodGet, "/sync/bootstrap", nil)

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if cookies := recorder.Result().Cookies(); len(cookies) != 0 {
		t.Fatalf("got cookies %v for nobody", cookies)
	}

	request = request.WithContext(session.ContextWithUserID(request.Context(), "user-1"))
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	cookies := recorder.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != accountCookie || !cookies[0].Secure || cookies[0].HttpOnly {
		t.Fatalf("got cookies %v", cookies)
	}

	request.Header.Set(accountHeader, cookies[0].Value)
	recorder = httptest.NewRecorder()
	mux.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("got status %d, want 200", recorder.Code)
	}
}
