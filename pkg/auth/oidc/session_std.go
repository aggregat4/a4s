package oidc

import (
	"net/http"

	"github.com/gorilla/sessions"
)

var STDSessionCookieName = "baselib-oidc-session-cookie"

// SessionStore is a wrapper around gorilla/sessions.Store
type SessionStoreStd struct {
	store *sessions.CookieStore
}

// NewSessionStore creates a new session store with the given secret key
func NewSessionStoreStd(secretKey []byte) *SessionStoreStd {
	return &SessionStoreStd{
		store: sessions.NewCookieStore(secretKey),
	}
}

// SetFlash sets a flash message with a given key (e.g., "success", "error")
func (s *SessionStoreStd) SetFlash(w http.ResponseWriter, r *http.Request, key, message string) error {
	session, err := s.store.Get(r, STDSessionCookieName)
	if err != nil {
		return err
	}

	session.AddFlash(message, key)
	return session.Save(r, w)
}

// GetFlashes retrieves and clears flash messages for the given keys
func (s *SessionStoreStd) GetFlashes(w http.ResponseWriter, r *http.Request) ([]string, []string, error) {
	session, err := s.store.Get(r, STDSessionCookieName)
	if err != nil {
		return nil, nil, err
	}

	var successFlashes = getSessionFlashesStd(session, "success")
	var errorFlashes = getSessionFlashesStd(session, "error")

	session.Save(r, w)
	return successFlashes, errorFlashes, nil
}

func getSessionFlashesStd(session *sessions.Session, key string) []string {
	flashes := session.Flashes(key)
	var flashesList []string
	for _, flash := range flashes {
		if msg, ok := flash.(string); ok {
			flashesList = append(flashesList, msg)
		}
	}
	return flashesList
}
