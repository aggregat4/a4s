package main

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

const runServerVariable = "TASKLISTS_TEST_RUN_SERVER"

// TestMain lets the tests run the real server: they start the test binary
// again, which then is the server.
func TestMain(m *testing.M) {
	if os.Getenv(runServerVariable) != "" {
		main()
		return
	}
	os.Exit(m.Run())
}

// startServer runs the server as its own process, in dev mode, and returns
// its address.
func startServer(t *testing.T) (*exec.Cmd, string) {
	t.Helper()
	staticDir := t.TempDir()
	for _, name := range requiredStaticAssets {
		writeTestFile(t, staticDir, name, "ok")
	}
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), runServerVariable+"=1", "PORT=0",
		"TASKLISTS_AUTH_MODE=dev", "TASKLISTS_STATIC_DIR="+staticDir, "TASKLISTS_DB_PATH="+t.TempDir()+"/test.db")
	logs, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })

	var output strings.Builder
	for lines := bufio.NewScanner(logs); lines.Scan(); {
		output.WriteString(lines.Text() + "\n")
		if _, address, found := strings.Cut(lines.Text(), "listening on "); found {
			go func() { _, _ = io.Copy(io.Discard, logs) }()
			_, port, _ := net.SplitHostPort(address)
			return cmd, "http://127.0.0.1:" + port
		}
	}
	t.Fatalf("the server did not start:\n%s", output.String())
	return nil, ""
}

// A server that ignored the old name of the database's path would start with
// an empty database, and look healthy.
func TestServerRefusesOldNamesOfSettings(t *testing.T) {
	t.Parallel()
	for setting, want := range map[string]string{
		"SERVER_DB_PATH=lists.db":  "SERVER_DB_PATH is now TASKLISTS_DB_PATH",
		"TASKLISTS_AUTH_MODE=none": `TASKLISTS_AUTH_MODE must be "oidc" or "dev"`,
	} {
		cmd := exec.Command(os.Args[0])
		cmd.Dir = t.TempDir()
		cmd.Env = append(os.Environ(), runServerVariable+"=1", "PORT=0", "TASKLISTS_AUTH_MODE=dev", setting)
		output, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(output), want) {
			t.Errorf("%s: %v, %s", setting, err, output)
		}
		if setting == "SERVER_DB_PATH=lists.db" {
			if files, _ := os.ReadDir(cmd.Dir); len(files) > 0 {
				t.Errorf("the server created %v", files)
			}
		}
	}
}

func TestServerSetsSecurityHeaders(t *testing.T) {
	t.Parallel()
	_, url := startServer(t)

	for _, path := range []string{"/", "/styles.css", "/sync/bootstrap", "/missing"} {
		res, err := http.Get(url + path)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		policy := res.Header.Get("Content-Security-Policy")
		if !strings.Contains(policy, "default-src 'self'") || strings.Contains(policy, "unsafe") {
			t.Errorf("%s: Content-Security-Policy = %q", path, policy)
		}
		if !strings.Contains(policy, "require-trusted-types-for 'script'; trusted-types lit-html task-markup service-worker") {
			t.Errorf("%s: Trusted Types are not enforced: %q", path, policy)
		}
		if got := res.Header.Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s: X-Content-Type-Options = %q", path, got)
		}
		if got := res.Header.Get("Referrer-Policy"); got != "same-origin" {
			t.Errorf("%s: Referrer-Policy = %q", path, got)
		}
	}
}

func TestServerRefusesHugeRequests(t *testing.T) {
	t.Parallel()
	_, url := startServer(t)

	for _, path := range []string{"/sync/push", "/sync/reset"} {
		body := `{"clientId":"c","datasetGenerationKey":"d","snapshot":"` + strings.Repeat("x", 16<<20) + `"}`
		if path == "/sync/push" {
			body = `{"datasetGenerationKey":"d","clientId":"` + strings.Repeat("x", 16<<20) + `"}`
		}
		res, err := http.Post(url+path, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != http.StatusRequestEntityTooLarge {
			t.Errorf("%s: status = %d, want 413", path, res.StatusCode)
		}
	}
}

func TestServerStopsCleanlyWithOpenEventStreams(t *testing.T) {
	t.Parallel()
	cmd, url := startServer(t)

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url+"/sync/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	stream := bufio.NewReader(res.Body)
	if line, err := stream.ReadString('\n'); err != nil || line != ":ok\n" {
		t.Fatalf("event stream started with %q, %v", line, err)
	}

	// The client may have opened a connection that it did not need, for which
	// the server would wait a few seconds.
	http.DefaultClient.CloseIdleConnections()
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadAll(stream); err != nil {
		t.Errorf("the event stream was cut off: %v", err)
	}
	// A stream that holds up the shutdown makes it fail.
	if err := cmd.Wait(); err != nil {
		t.Errorf("the server did not stop cleanly: %v", err)
	}
}
