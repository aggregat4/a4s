package main

// An end-to-end test of the server: it builds the real binary, starts it with a
// configuration file and stops it as systemd does.

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestStartingAndStoppingTheServer(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "server")
	out, err := exec.Command("go", "build", "-o", binary, ".").CombinedOutput()
	require.NoError(t, err, string(out))

	port := freePort(t)
	baseURL := fmt.Sprintf("http://localhost:%d", port)
	var output bytes.Buffer
	cmd := exec.Command(binary, "-config", writeConfig(t, dir, port, baseURL))
	cmd.Stdout, cmd.Stderr = &output, &output
	require.NoError(t, cmd.Start())
	stopped := make(chan error, 1)
	go func() { stopped <- cmd.Wait() }()
	t.Cleanup(func() { _ = cmd.Process.Kill() })

	require.Eventually(t, func() bool {
		res, err := http.Get(baseURL + "/status")
		if err != nil {
			return false
		}
		_ = res.Body.Close()
		return res.StatusCode == http.StatusOK
	}, 10*time.Second, 20*time.Millisecond, "the server did not start")

	require.NoError(t, cmd.Process.Signal(syscall.SIGTERM))
	err = <-stopped
	require.NoError(t, err, output.String())
}

func TestCheckingTheConfiguration(t *testing.T) {
	dir := t.TempDir()
	path := writeConfig(t, dir, 1, "http://localhost:1")
	out, err := exec.Command("go", "run", ".", "-check", "-config", path).CombinedOutput()
	require.NoError(t, err, string(out))
	require.Contains(t, string(out), "is valid")
	require.NoFileExists(t, filepath.Join(dir, "idp.sqlite.sqlite"), "the server did not start")

	require.NoError(t, os.WriteFile(path, []byte("{\n  serverport: 1\n}"), 0o600))
	out, err = exec.Command("go", "run", ".", "-check", "-config", path).CombinedOutput()
	require.Error(t, err)
	require.Contains(t, string(out), "line 2")
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = l.Close() }()
	return l.Addr().(*net.TCPAddr).Port
}

func writeConfig(t *testing.T, dir string, port int, baseURL string) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	public, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	require.NoError(t, err)
	write := func(name string, content []byte) string {
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, content, 0o600))
		return path
	}
	config, err := json.Marshal(map[string]any{
		"databasefilename":      filepath.Join(dir, "idp.sqlite"),
		"serverport":            port,
		"baseurl":               baseURL,
		"privatekeypemfilename": write("private.pem", pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})),
		"publickeypemfilename":  write("public.pem", pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: public})),
		"registeredclients":     []any{},
		"jwt":                   map[string]any{"idtokenvalidityminutes": 5},
		"smtp":                  map[string]any{"host": "localhost", "port": 1, "username": "u", "password": "p", "fromEmail": "idp@example.com", "fromName": "IDP", "useTls": false},
	})
	require.NoError(t, err)
	return write("config.json", config)
}
