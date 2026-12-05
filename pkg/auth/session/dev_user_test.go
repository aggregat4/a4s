package session

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDevUserMiddlewareUsesTheRequestedUser(t *testing.T) {
	var got string
	handler := DevUserMiddleware("")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, _ = UserIDFromContext(r.Context())
	}))

	for _, tc := range []struct{ cookie, want string }{
		{"", "dev-user"},
		{"e2e-1", "e2e-1"},
	} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		if tc.cookie != "" {
			req.AddCookie(&http.Cookie{Name: DevUserCookie, Value: tc.cookie})
		}
		handler.ServeHTTP(httptest.NewRecorder(), req)
		if got != tc.want {
			t.Errorf("cookie %q: user %q, want %q", tc.cookie, got, tc.want)
		}
	}
}

func TestDevCookieUserMiddlewareIsSignedOutWithoutTheCookie(t *testing.T) {
	var got string
	var signedIn bool
	handler := DevCookieUserMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, signedIn = UserIDFromContext(r.Context())
	}))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	handler.ServeHTTP(httptest.NewRecorder(), req)
	if signedIn {
		t.Errorf("without a cookie: signed in as %q", got)
	}
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: DevUserCookie, Value: "e2e-1"})
	handler.ServeHTTP(httptest.NewRecorder(), req)
	if !signedIn || got != "e2e-1" {
		t.Errorf("with a cookie: user %q, signed in %v", got, signedIn)
	}
}
