package main

// End-to-end tests of the server: they build the real binary and start it with
// settings from the environment, as systemd does.

import (
	"bytes"
	"fmt"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/aggregat4/a4s/pkg/auth/session"
	"github.com/aggregat4/a4s/pkg/testing/oidcmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStartingWithTheDocumentedSettings(t *testing.T) {
	port := freePort(t)
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	dbPath := filepath.Join(t.TempDir(), "new", "rssgrid.db")
	cmd, output := command(t, port, baseURL, "RSSGRID_DB_PATH="+dbPath, "RSSGRID_UPDATE_INTERVAL=1h")
	require.NoError(t, cmd.Start())
	stopped := make(chan error, 1)
	go func() { stopped <- cmd.Wait() }()
	t.Cleanup(func() { _ = cmd.Process.Kill() })

	require.Eventually(t, func() bool {
		res, err := http.Get(baseURL + "/favicon.svg")
		if err != nil {
			return false
		}
		_ = res.Body.Close()
		return true
	}, 10*time.Second, 20*time.Millisecond, "the server did not start")

	// Signing in ends with a session cookie for HTTPS only, unless the
	// settings say otherwise.
	jar, err := cookiejar.New(nil)
	require.NoError(t, err)
	var signedIn *http.Response
	client := &http.Client{Jar: jar, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if strings.HasPrefix(via[len(via)-1].URL.String(), baseURL+"/auth/callback") {
			signedIn = req.Response
			return http.ErrUseLastResponse
		}
		return nil
	}}
	res, err := client.Get(baseURL + "/")
	require.NoError(t, err)
	_ = res.Body.Close()
	require.NotNil(t, signedIn, output.String())
	i := slices.IndexFunc(signedIn.Cookies(), func(c *http.Cookie) bool { return c.Name == session.CookieName })
	require.GreaterOrEqual(t, i, 0, "no session cookie")
	assert.True(t, signedIn.Cookies()[i].Secure)
	assert.FileExists(t, dbPath)

	require.NoError(t, cmd.Process.Signal(syscall.SIGTERM))
	require.NoError(t, <-stopped, output.String())
}

func TestWrongSettingsAreNamed(t *testing.T) {
	for setting, want := range map[string]string{
		"RSSGRID_UPDATE_INTERVAL=30":            "RSSGRID_UPDATE_INTERVAL",
		"RSSGRID_SESSION_KEY=replace-this":      "session key must be at least 32",
		"OIDC_ISSUER_URL=":                      "oidc issuer",
		"OIDC_ISSUER_URL=http://127.0.0.1:1/no": "sign-in",
	} {
		t.Run(setting, func(t *testing.T) {
			cmd, output := command(t, freePort(t), "http://127.0.0.1", "RSSGRID_DB_PATH="+filepath.Join(t.TempDir(), "rssgrid.db"), setting)
			assert.Error(t, cmd.Run())
			assert.Contains(t, output.String(), want)
			assert.NotContains(t, output.String(), "panic")
		})
	}
}

var binary string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "rssgrid")
	if err != nil {
		panic(err)
	}
	binary = filepath.Join(dir, "rssgrid")
	if out, err := exec.Command("go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		panic(string(out))
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// command is the server with everything it needs to start; later settings
// replace earlier ones.
func command(t *testing.T, port int, baseURL string, settings ...string) (*exec.Cmd, *bytes.Buffer) {
	t.Helper()
	redirectURL := baseURL + "/auth/callback"
	idp, err := oidcmock.Run("rssgrid", "secret", redirectURL, map[string]any{"sub": "somebody"}, "127.0.0.1")
	require.NoError(t, err)
	t.Cleanup(idp.Close)
	output := new(bytes.Buffer)
	cmd := exec.Command(binary)
	cmd.Env = append([]string{
		fmt.Sprintf("PORT=%d", port),
		"OIDC_ISSUER_URL=" + idp.Issuer(), "OIDC_CLIENT_ID=rssgrid", "OIDC_CLIENT_SECRET=secret", "OIDC_REDIRECT_URL=" + redirectURL,
		"RSSGRID_SESSION_KEY=" + strings.Repeat("k", 32),
	}, settings...)
	cmd.Stdout, cmd.Stderr = output, output
	return cmd, output
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = l.Close() }()
	return l.Addr().(*net.TCPAddr).Port
}
