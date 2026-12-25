package oidc

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/aggregat4/a4s/pkg/crypto"
	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// OidcConfiguration represents the OIDC middleware using standard net/http
type OidcConfiguration struct {
	IdpServerUrl string
	ClientId     string
	ClientSecret string
	RedirectUrl  string
	Skipper      func(r *http.Request) bool
	oidcProvider *oidc.Provider
	oidcConfig   oauth2.Config
	cookieSecure bool
}

// CreateOidcConfiguration creates a new OIDC middleware instance using standard
// net/http. It asks the provider for its addresses, so it fails without it.
// With cookieSecure, browsers send its cookie over HTTPS only.
func CreateOidcConfiguration(idpServerUrl string, clientId string, clientSecret string, redirectUrl string, cookieSecure bool) (*OidcConfiguration, error) {
	ctx := context.Background()
	createdOidcProvider, err := oidc.NewProvider(ctx, idpServerUrl)
	if err != nil {
		return nil, fmt.Errorf("OpenID Provider %s: %w", idpServerUrl, err)
	}
	return &OidcConfiguration{
		IdpServerUrl: idpServerUrl,
		ClientId:     clientId,
		ClientSecret: clientSecret,
		RedirectUrl:  redirectUrl,
		oidcProvider: createdOidcProvider,
		oidcConfig: oauth2.Config{
			ClientID:     clientId,
			ClientSecret: clientSecret,
			RedirectURL:  redirectUrl,
			Endpoint:     createdOidcProvider.Endpoint(),
			Scopes:       []string{oidc.ScopeOpenID},
		},
		cookieSecure: cookieSecure,
	}, nil
}

// oidcStateCookieName is the cookie that proves that a callback answers an
// authorization request of this browser. All attempts of a browser that are in
// progress share its value, so that tabs can sign in side by side.
const oidcStateCookieName = "oidc-callback-state-cookie"

// signInTime is how long the user can take at the provider.
const signInTime = time.Hour

// CreateOidcAuthenticationMiddleware returns a middleware function that handles OIDC authentication
func (oidcMiddleware *OidcConfiguration) CreateOidcAuthenticationMiddleware(isAuthenticated func(r *http.Request) bool, skipper func(r *http.Request) bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if skipper(r) || isAuthenticated(r) {
				next.ServeHTTP(w, r)
				return
			}
			nonce := stateNonce(r)
			if nonce == "" {
				generated, err := crypto.RandomString(16)
				if err != nil {
					http.Error(w, "Unauthorized", http.StatusUnauthorized)
					return
				}
				nonce = generated
			}
			oidcMiddleware.setStateCookie(w, nonce, int(signInTime.Seconds()))
			http.Redirect(w, r, oidcMiddleware.oidcConfig.AuthCodeURL(newState(nonce, r)), http.StatusFound)
		})
	}
}

func (oidcMiddleware *OidcConfiguration) setStateCookie(w http.ResponseWriter, nonce string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     oidcStateCookieName,
		Value:    nonce,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   oidcMiddleware.cookieSecure,
		SameSite: http.SameSiteLaxMode,
	})
}

// newState returns the state of an authorization request: the nonce and, after
// a "|", the page to return to. The address of a form that was sent is no page.
func newState(nonce string, r *http.Request) string {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return nonce
	}
	return nonce + "|" + base64.StdEncoding.EncodeToString([]byte(r.URL.String()))
}

// stateNonce returns the nonce of the browser's attempts to sign in, or
// nothing. Cookies of earlier versions have the page behind it.
func stateNonce(r *http.Request) string {
	cookie, err := r.Cookie(oidcStateCookieName)
	if err != nil {
		return ""
	}
	nonce, _, _ := strings.Cut(cookie.Value, "|")
	return nonce
}

// returnAddress returns the page of the application that a state names, or the
// fallback. It never leads to another site, whoever made the state.
func returnAddress(state, fallback string) string {
	_, encoded, _ := strings.Cut(state, "|")
	address, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(address) == 0 {
		return fallback
	}
	// Browsers read an address that starts with two slashes, or with a slash
	// and a backslash, as another site.
	return "/" + strings.TrimLeft(string(address), `/\`)
}

// CreateOidcCallbackHandler creates a handler for the OIDC callback endpoint.
// startSession signs the user of a verified token in; then the browser goes back
// to the page where the sign-in began, or to the fallback address.
func (oidcMiddleware *OidcConfiguration) CreateOidcCallbackHandler(
	isAuthenticated func(r *http.Request) bool,
	startSession func(w http.ResponseWriter, r *http.Request, idToken *oidc.IDToken) error,
	fallback string,
) http.HandlerFunc {
	verifier := oidcMiddleware.oidcProvider.Verifier(&oidc.Config{ClientID: oidcMiddleware.oidcConfig.ClientID})
	return func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		state := query.Get("state")
		page := returnAddress(state, fallback)

		nonce, _, _ := strings.Cut(state, "|")
		if nonce == "" || nonce != stateNonce(r) {
			// Repeating a sign-in that worked, as by going back, is no problem.
			if isAuthenticated(r) {
				http.Redirect(w, r, page, http.StatusFound)
				return
			}
			log.Println("sign-in failed: it took too long, or began in another browser")
			signInFailed(w, page)
			return
		}
		if reason := query.Get("error"); reason != "" {
			log.Printf("sign-in failed: the provider answered %q: %q", reason, query.Get("error_description"))
			signInFailed(w, page)
			return
		}
		idToken, err := oidcMiddleware.exchange(r.Context(), verifier, query.Get("code"))
		if err != nil {
			log.Printf("sign-in failed: %v", err)
			signInFailed(w, page)
			return
		}
		if err := startSession(w, r, idToken); err != nil {
			log.Printf("sign-in failed: %v", err)
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		oidcMiddleware.setStateCookie(w, "", -1)
		http.Redirect(w, r, page, http.StatusFound)
	}
}

// exchange redeems an authorization code for the verified identity of the user.
func (oidcMiddleware *OidcConfiguration) exchange(ctx context.Context, verifier *oidc.IDTokenVerifier, code string) (*oidc.IDToken, error) {
	token, err := oidcMiddleware.oidcConfig.Exchange(ctx, code)
	if err != nil {
		return nil, err
	}
	rawIDToken, ok := token.Extra("id_token").(string)
	if !ok {
		return nil, errors.New("the provider sent no ID token")
	}
	return verifier.Verify(ctx, rawIDToken)
}

var signInFailedPage = template.Must(template.New("").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Not signed in</title>
</head>
<body>
<main>
<h1>Not signed in</h1>
<p>Signing in did not work, or it took too long.</p>
<p><a href="{{.}}">Try again</a></p>
</main>
</body>
</html>
`))

// signInFailed offers another attempt. It does not start one by itself, which
// could go on forever.
func signInFailed(w http.ResponseWriter, page string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusUnauthorized)
	if err := signInFailedPage.Execute(w, page); err != nil {
		log.Println(err)
	}
}
