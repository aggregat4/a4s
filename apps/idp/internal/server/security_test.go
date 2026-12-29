package server_test

import (
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/aggregat4/a4s/apps/idp/internal/repository"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoginNeverRedirectsToAnUnregisteredAddress(t *testing.T) {
	httpServer, controller := waitForServer(t)
	defer cleanupTest(t, httpServer, controller)
	createVerifiedTestUser(t, controller, TestUsername, TestPassword)
	client := createTestHttpClient()

	const evil = "https://evil.example/x"
	for name, form := range map[string]url.Values{
		"unknown client":             {"clientid": {"nope"}, "redirecturi": {evil}},
		"unregistered address":       {"clientid": {TestClientid}, "redirecturi": {evil}},
		"address of another client":  {"clientid": {TestClientid}, "redirecturi": {OtherRedirectUri}},
		"unknown client, known user": {"clientid": {"nope"}, "redirecturi": {evil}, "username": {TestUsername}, "password": {TestPassword}},
		"wrong password":             {"clientid": {TestClientid}, "redirecturi": {evil}, "username": {TestUsername}, "password": {"wrong"}},
	} {
		t.Run(name, func(t *testing.T) {
			res := makePostRequest(t, client, LoginUrl, form)
			assert.Equal(t, http.StatusBadRequest, res.StatusCode)
			assert.Empty(t, res.Header.Get("Location"))

			// A link must not do what the form does.
			res = makeGetRequest(t, client, LoginUrl+"?"+form.Encode())
			assert.Equal(t, http.StatusOK, res.StatusCode)
			assert.Empty(t, res.Header.Get("Location"))
		})
	}
}

func TestLoginIgnoresCredentialsInTheAddress(t *testing.T) {
	httpServer, controller := waitForServer(t)
	defer cleanupTest(t, httpServer, controller)
	createVerifiedTestUser(t, controller, TestUsername, TestPassword)

	query := url.Values{"clientid": {TestClientid}, "redirecturi": {TestRedirectUri}, "username": {TestUsername}, "password": {TestPassword}}
	res := makeGetRequest(t, createTestHttpClient(), LoginUrl+"?"+query.Encode())
	assert.Equal(t, http.StatusOK, res.StatusCode)
	assert.Empty(t, res.Header.Get("Location"))
}

func TestAuthorizationCodeExpiresWithoutTheCleanupJob(t *testing.T) {
	loadKeys(t)
	config := serverConfig
	config.CleanupConfig.CleanupInterval = time.Hour
	httpServer, controller := waitForServerWithDependencies(t, config, &MockEmailService{}, &MockCaptchaVerifier{})
	defer cleanupTest(t, httpServer, controller)
	createVerifiedTestUser(t, controller, TestUsername, TestPassword)

	for age, want := range map[time.Duration]int{9 * time.Minute: http.StatusOK, 11 * time.Minute: http.StatusBadRequest} {
		code := saveCode(t, *controller.Store, time.Now().Add(-age))
		_, res := exchangeAuthorizationCodeForTokens(t, createTestHttpClient(), TestClientid, TestSecret, TestRedirectUri, code)
		assert.Equal(t, want, res.StatusCode, "a code that is %s old", age)
	}
}

func TestConcurrentRequestsRedeemAnAuthorizationCodeOnce(t *testing.T) {
	loadKeys(t)
	httpServer, controller := waitForServerWithDatabase(t, filepath.Join(t.TempDir(), "idp.sqlite"), serverConfig, &MockEmailService{}, &MockCaptchaVerifier{})
	defer cleanupTest(t, httpServer, controller)
	createVerifiedTestUser(t, controller, TestUsername, TestPassword)

	for range 10 {
		code := saveCode(t, *controller.Store, time.Now())
		statuses := make([]int, 4)
		var wg sync.WaitGroup
		for i := range statuses {
			wg.Go(func() {
				res, _, err := doTokenRequest(createTestHttpClient(), TestClientid, TestSecret, url.Values{
					"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {TestRedirectUri},
				})
				if assert.NoError(t, err) {
					statuses[i] = res.StatusCode
				}
			})
		}
		wg.Wait()
		assert.ElementsMatch(t, []int{http.StatusOK, http.StatusBadRequest, http.StatusBadRequest, http.StatusBadRequest}, statuses)
	}
}

func TestResponsesCarrySecurityHeaders(t *testing.T) {
	httpServer, controller := waitForServer(t)
	defer cleanupTest(t, httpServer, controller)
	client := createTestHttpClient()

	inlineScript := regexp.MustCompile(`<script(?:\s+type="[^"]*")?>`)
	for _, path := range []string{
		"/", "/login", "/register", "/forgot-password", "/reset-password?token=x", "/delete-account", "/verify-delete?token=x", "/verify",
		"/public/styles/main.css", "/public/scripts/altcha.min.js", "/status", "/missing",
	} {
		res := makeGetRequest(t, client, "http://localhost:1323"+path)
		policy := res.Header.Get("Content-Security-Policy")
		assert.Contains(t, policy, "default-src 'self'", path)
		assert.Contains(t, policy, "frame-ancestors 'none'", path)
		trustedTypes := "require-trusted-types-for 'script'; trusted-types 'none'"
		if path == "/register" {
			trustedTypes = "require-trusted-types-for 'script'; trusted-types default"
		}
		assert.Contains(t, policy, trustedTypes, path)
		assert.NotContains(t, policy, "form-action", "%s: the login form ends at the client's address", path)
		assert.Equal(t, "nosniff", res.Header.Get("X-Content-Type-Options"), path)
		assert.Equal(t, "same-origin", res.Header.Get("Referrer-Policy"), path)
		assert.NotRegexp(t, inlineScript, readBody(res), "%s: the policy blocks inline scripts", path)
	}
}

// The server logs to the standard output of its process, so this test runs
// itself as a process of its own to read the log.
func TestLogContainsNoSecretsFromLinks(t *testing.T) {
	const childVariable = "A4_IDP_TEST_LOG_CHILD"
	secrets := map[string]string{ // token: type
		"secret-registration":         "registration",
		"secret-expired-registration": "registration",
		"secret-reset":                "password_reset",
		"secret-deletion":             "delete_account",
		"secret-expired-deletion":     "delete_account",
	}
	if os.Getenv(childVariable) == "" {
		command := exec.Command(os.Args[0], "-test.run=^TestLogContainsNoSecretsFromLinks$")
		command.Env = append(os.Environ(), childVariable+"=1")
		output, err := command.CombinedOutput()
		require.NoError(t, err, string(output))
		assert.Contains(t, string(output), "/reset-password", "the log should name the requested pages")
		assert.NotContains(t, string(output), "secret-")
		return
	}

	httpServer, controller := waitForServer(t)
	defer cleanupTest(t, httpServer, controller)
	createVerifiedTestUser(t, controller, TestUsername, TestPassword)
	now := time.Now()
	for token, tokenType := range secrets {
		expires := now.Add(time.Hour)
		if regexp.MustCompile("expired").MatchString(token) {
			expires = now.Add(-time.Hour)
		}
		createVerificationToken(t, controller, token, TestUsername, tokenType, now.Unix(), expires.Unix())
	}

	client := createTestHttpClient()
	const base = "http://localhost:1323"
	for _, path := range []string{
		"/verify?code=secret-expired-registration", "/verify?code=secret-unknown", "/verify?code=secret-registration",
		"/reset-password?token=secret-reset", "/verify-delete?token=secret-deletion",
	} {
		makeGetRequest(t, client, base+path)
	}
	makePostRequest(t, client, base+"/verify", url.Values{"code": {"secret-unknown"}})
	makePostRequest(t, client, base+"/verify-delete", url.Values{"code": {"secret-expired-deletion"}})
	makePostRequest(t, client, base+"/reset-password", url.Values{"token": {"secret-reset"}, "password": {"secret-password"}, "confirmPassword": {"secret-password"}})
}

func saveCode(t *testing.T, store repository.Store, created time.Time) string {
	t.Helper()
	code := uuid.NewString()
	require.NoError(t, store.SaveCode(repository.Code{
		Code: code, Email: TestUsername, ClientId: TestClientid, RedirectUri: TestRedirectUri, Created: created.Unix(), Scopes: "openid",
	}))
	return code
}
