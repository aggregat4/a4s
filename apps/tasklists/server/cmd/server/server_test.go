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
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(listener.Addr().String())
	_ = listener.Close()

	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), runServerVariable+"=1", "PORT="+port,
		"SERVER_AUTH_MODE=dev", "SERVER_STATIC_DIR="+staticDir, "SERVER_DB_PATH="+t.TempDir()+"/test.db")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })

	url := "http://127.0.0.1:" + port
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		res, err := http.Get(url + "/healthz")
		if err == nil {
			_ = res.Body.Close()
			return cmd, url
		}
		if time.Now().After(deadline) {
			t.Fatalf("the server did not start: %v", err)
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

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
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

	asked := time.Now()
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadAll(stream); err != nil {
		t.Errorf("the event stream was cut off: %v", err)
	}
	if err := cmd.Wait(); err != nil {
		t.Errorf("the server did not stop cleanly: %v", err)
	}
	if took := time.Since(asked); took > 5*time.Second {
		t.Errorf("stopping took %s: an open event stream holds it up", took)
	}
}
