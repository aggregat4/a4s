package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"time"

	"github.com/aggregat4/a4s/pkg/auth/session"
)

const (
	// accountCookie tells the app whose lists to open. It is not a credential:
	// the session decides what a request may read.
	accountCookie = "tasklists_account"
	// accountHeader names the account whose lists the app has open. A request is
	// refused when somebody else is signed in, so that lists never mix.
	accountHeader = "Tasklists-Account"
)

// accountID names a user in the browser without giving away who it is.
func accountID(userID string) string {
	sum := sha256.Sum256([]byte(userID))
	return hex.EncodeToString(sum[:16])
}

// WithAccountCookie sets the account cookie on responses to signed-in users. It
// outlives the session, as the app also opens the lists offline.
func WithAccountCookie(secure bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if userID, ok := session.UserIDFromContext(r.Context()); ok {
			http.SetCookie(w, &http.Cookie{
				Name:     accountCookie,
				Value:    accountID(userID),
				Path:     "/",
				MaxAge:   int((365 * 24 * time.Hour).Seconds()),
				Secure:   secure,
				SameSite: http.SameSiteLaxMode,
			})
		}
		next.ServeHTTP(w, r)
	})
}
