package server_test

import (
	"database/sql"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/aggregat4/a4s/apps/idp/internal/repository"
	"github.com/aggregat4/a4s/apps/idp/internal/server"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	ownerEmail       = "owner@example.com"
	ownerPassword    = "owners-password"
	intruderPassword = "intruders-password"
)

func TestLoginRequiresVerifiedEmail(t *testing.T) {
	httpServer, controller := waitForServer(t)
	defer cleanupTest(t, httpServer, controller)
	client := createTestHttpClient()

	link := registerAndGetLink(t, client, controller, ownerPassword)

	params := loginRedirectParams(t, client, ownerPassword)
	assert.Empty(t, params.Get("code"))
	assert.Equal(t, "access_denied", params.Get("error"))
	assert.Equal(t, "Email address not verified", params.Get("error_description"))

	// Only somebody who knows the password learns that the account exists.
	params = loginRedirectParams(t, client, "wrong-password")
	assert.Equal(t, "Invalid credentials", params.Get("error_description"))

	// The login without a client is refused as well.
	res := makePostRequest(t, client, LoginUrl, url.Values{"username": {ownerEmail}, "password": {ownerPassword}})
	assert.Equal(t, http.StatusUnauthorized, res.StatusCode)

	assert.Equal(t, http.StatusOK, makeGetRequest(t, client, link).StatusCode)
	assertCanLogIn(t, client, ownerPassword)
}

func TestVerificationLinkActivatesThePasswordItWasRequestedWith(t *testing.T) {
	tests := []struct {
		name      string
		passwords []string // in the order of registration
	}{
		{"owner registers after an intruder", []string{intruderPassword, ownerPassword}},
		{"owner registers before an intruder", []string{ownerPassword, intruderPassword}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			httpServer, controller := waitForServer(t)
			defer cleanupTest(t, httpServer, controller)
			client := createTestHttpClient()

			links := map[string]string{}
			for _, password := range test.passwords {
				links[password] = registerAndGetLink(t, client, controller, password)
				passResendDelay(t)
			}

			assert.Equal(t, http.StatusOK, makeGetRequest(t, client, links[ownerPassword]).StatusCode)
			assertCanLogIn(t, client, ownerPassword)
			assertCannotLogIn(t, client, intruderPassword)

			// The other link must not replace the password of the verified account.
			assert.Equal(t, http.StatusBadRequest, makeGetRequest(t, client, links[intruderPassword]).StatusCode)
			assertCanLogIn(t, client, ownerPassword)
			assertCannotLogIn(t, client, intruderPassword)
		})
	}
}

func TestVerificationRejectsOtherKindsOfToken(t *testing.T) {
	httpServer, controller := waitForServer(t)
	defer cleanupTest(t, httpServer, controller)
	client := createTestHttpClient()
	createVerifiedTestUser(t, controller, ownerEmail, ownerPassword)

	makePostRequest(t, client, "http://localhost:1323/forgot-password", url.Values{"email": {ownerEmail}})
	tokens, err := controller.Store.FindVerificationTokenByEmail(ownerEmail)
	require.NoError(t, err)
	require.Len(t, tokens, 1)

	res := makeGetRequest(t, client, "http://localhost:1323/verify?code="+tokens[0].Token)
	assert.Equal(t, http.StatusBadRequest, res.StatusCode)
	assertCanLogIn(t, client, ownerPassword)
}

// registerAndGetLink registers the owner's address and returns the link that
// was emailed to it.
func registerAndGetLink(t *testing.T, client *http.Client, controller server.Controller, password string) string {
	t.Helper()
	res := makePostRequest(t, client, "http://localhost:1323/register", url.Values{
		"email":           {ownerEmail},
		"password":        {password},
		"confirmPassword": {password},
		"altcha":          {"mock-solution"},
	})
	require.Equal(t, http.StatusOK, res.StatusCode)

	sent := controller.EmailService.(*MockEmailService).SentEmails
	require.NotEmpty(t, sent)
	last := sent[len(sent)-1]
	require.Equal(t, ownerEmail, last.ToEmail)
	_, code, found := strings.Cut(last.Content, "/verify?code=")
	require.True(t, found, "no verification link in %q", last.Content)
	return "http://localhost:1323/verify?code=" + code
}

// passResendDelay makes the links sent so far old enough for another one to be
// requested.
func passResendDelay(t *testing.T) {
	t.Helper()
	db, err := sql.Open("sqlite3", repository.CreateInMemoryDbUrl())
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec("UPDATE verification_tokens SET created = created - 600")
	require.NoError(t, err)
}

func loginRedirectParams(t *testing.T, client *http.Client, password string) url.Values {
	t.Helper()
	res := performAuthorizeAndLoginForClient(t, client, TestClientid, TestRedirectUri, ownerEmail, password, "openid")
	require.Equal(t, http.StatusFound, res.StatusCode)
	location, err := url.Parse(res.Header.Get("Location"))
	require.NoError(t, err)
	return location.Query()
}

func assertCanLogIn(t *testing.T, client *http.Client, password string) {
	t.Helper()
	assert.NotEmpty(t, loginRedirectParams(t, client, password).Get("code"))
}

func assertCannotLogIn(t *testing.T, client *http.Client, password string) {
	t.Helper()
	params := loginRedirectParams(t, client, password)
	assert.Empty(t, params.Get("code"))
	assert.Equal(t, "access_denied", params.Get("error"))
}
