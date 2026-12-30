package server_test

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"
)

const site = "http://localhost:1323"

func TestTheEmailedLinkDeletesTheAccount(t *testing.T) {
	httpServer, controller := waitForServer(t)
	defer cleanupTest(t, httpServer, controller)
	client := createTestHttpClient()
	createVerifiedTestUser(t, controller, ownerEmail, ownerPassword)

	makePostRequest(t, client, site+"/delete-account", url.Values{"email": {ownerEmail}})
	sent := controller.EmailService.(*MockEmailService).SentEmails
	require.Len(t, sent, 1)
	_, token, found := strings.Cut(sent[0].Content, "/verify-delete?token=")
	require.True(t, found, "no deletion link in %q", sent[0].Content)

	// Opening the link, as mail scanners do, only asks for a confirmation.
	res := makeGetRequest(t, client, site+"/verify-delete?token="+token)
	require.Equal(t, http.StatusOK, res.StatusCode)
	assertCanLogIn(t, client, ownerPassword)

	res = submitForm(t, client, res, nil)
	assert.Equal(t, http.StatusOK, res.StatusCode)
	assert.Contains(t, readBody(res), "deleted successfully")
	assertCannotLogIn(t, client, ownerPassword)
}

func TestResetPasswordChecksTheLength(t *testing.T) {
	httpServer, controller := waitForServer(t)
	defer cleanupTest(t, httpServer, controller)
	client := createTestHttpClient()
	createVerifiedTestUser(t, controller, ownerEmail, ownerPassword)
	makePostRequest(t, client, site+"/forgot-password", url.Values{"email": {ownerEmail}})
	tokens, err := controller.Store.FindVerificationTokenByEmail(ownerEmail)
	require.NoError(t, err)
	require.Len(t, tokens, 1)

	reset := func(password string) *http.Response {
		return makePostRequest(t, client, site+"/reset-password", url.Values{
			"token": {tokens[0].Token}, "password": {password}, "confirmPassword": {password},
		})
	}
	res := reset("1234567")
	assert.Equal(t, http.StatusBadRequest, res.StatusCode)
	assert.Contains(t, readBody(res), "Password must be at least 8 characters long")
	res = reset(strings.Repeat("x", 73))
	assert.Equal(t, http.StatusBadRequest, res.StatusCode)
	assert.Contains(t, readBody(res), "Password is too long")
	assertCanLogIn(t, client, ownerPassword)

	// The link still works for another attempt.
	assert.Equal(t, http.StatusOK, reset(strings.Repeat("x", 72)).StatusCode)
	assertCanLogIn(t, client, strings.Repeat("x", 72))
}

func TestLinksOnThePagesLeadSomewhere(t *testing.T) {
	httpServer, controller := waitForServer(t)
	defer cleanupTest(t, httpServer, controller)
	client := createTestHttpClient()

	for _, path := range []string{
		"/", "/login", "/register", "/verify", "/forgot-password", "/reset-password", "/delete-account", "/verify-delete",
	} {
		links := elements(t, makeGetRequest(t, client, site+path), "a")
		require.NotEmpty(t, links, "links on %s", path)
		for _, link := range links {
			res := makeGetRequest(t, client, site+link["href"])
			assert.Equal(t, http.StatusOK, res.StatusCode, "%s on %s", link["href"], path)
		}
	}
}

func TestEveryPageHasAnIcon(t *testing.T) {
	httpServer, controller := waitForServer(t)
	defer cleanupTest(t, httpServer, controller)
	client := createTestHttpClient()

	for _, path := range []string{
		"/", "/login", "/register", "/verify", "/forgot-password", "/reset-password", "/delete-account", "/verify-delete",
	} {
		var icons []string
		for _, link := range elements(t, makeGetRequest(t, client, site+path), "link") {
			if link["rel"] == "icon" {
				icons = append(icons, link["href"])
			}
		}
		require.Len(t, icons, 1, "icons of %s", path)
		res := makeGetRequest(t, client, site+icons[0])
		assert.Equal(t, http.StatusOK, res.StatusCode, "icon of %s", path)
		assert.Equal(t, "image/svg+xml", res.Header.Get("Content-Type"), "icon of %s", path)
	}
}

func TestPasswordManagersKnowWhatTheFieldsAreFor(t *testing.T) {
	httpServer, controller := waitForServer(t)
	defer cleanupTest(t, httpServer, controller)
	client := createTestHttpClient()

	for path, want := range map[string]map[string]string{
		"/login":                  {"username": "username", "password": "current-password"},
		"/register":               {"email": "email", "password": "new-password", "confirmPassword": "new-password"},
		"/reset-password?token=x": {"password": "new-password", "confirmPassword": "new-password"},
	} {
		got := map[string]string{}
		for _, input := range elements(t, makeGetRequest(t, client, site+path), "input") {
			if input["type"] != "hidden" {
				got[input["name"]] = input["autocomplete"]
			}
		}
		assert.Equal(t, want, got, "fields on %s", path)
	}
}

// submitForm sends the form on a page with the values it came with, if a
// browser would let them pass, and what the user entered.
func submitForm(t *testing.T, client *http.Client, page *http.Response, entered url.Values) *http.Response {
	t.Helper()
	body := readBody(page)
	form := parseElements(t, body, "form")
	require.Len(t, form, 1)
	values := url.Values{}
	for _, input := range parseElements(t, body, "input") {
		if entered.Has(input["name"]) {
			values[input["name"]] = entered[input["name"]]
			continue
		}
		value := input["value"]
		if _, required := input["required"]; required {
			require.NotEmpty(t, value, "input %s", input["name"])
		}
		if pattern := input["pattern"]; pattern != "" {
			require.Regexp(t, regexp.MustCompile("^(?:"+pattern+")$"), value, "input %s", input["name"])
		}
		values.Set(input["name"], value)
	}
	return makePostRequest(t, client, site+form[0]["action"], values)
}

func elements(t *testing.T, res *http.Response, tag string) []map[string]string {
	t.Helper()
	return parseElements(t, readBody(res), tag)
}

// parseElements returns the attributes of the elements with this tag.
func parseElements(t *testing.T, body, tag string) []map[string]string {
	t.Helper()
	document, err := html.Parse(strings.NewReader(body))
	require.NoError(t, err)
	var found []map[string]string
	for node := range document.Descendants() {
		if node.Type == html.ElementNode && node.Data == tag {
			attributes := map[string]string{}
			for _, attribute := range node.Attr {
				attributes[attribute.Key] = attribute.Val
			}
			found = append(found, attributes)
		}
	}
	return found
}
