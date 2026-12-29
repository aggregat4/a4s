package httpserver

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewSetsEveryTimeout(t *testing.T) {
	server := New(":0", http.NotFoundHandler())
	assert.NotZero(t, server.ReadHeaderTimeout)
	assert.NotZero(t, server.ReadTimeout)
	assert.NotZero(t, server.WriteTimeout)
	assert.NotZero(t, server.IdleTimeout)
}

func TestRunReportsAnAddressInUse(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = taken.Close() }()

	assert.Error(t, Run(t.Context(), New(taken.Addr().String(), http.NotFoundHandler())))
}

func TestShutdownLetsARunningRequestFinish(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()

	stopping := make(chan struct{})
	server := New("", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stop()
		<-stopping
		assert.NoError(t, r.Context().Err())
		_, _ = io.WriteString(w, "done")
	}))
	server.RegisterOnShutdown(func() { close(stopping) })
	stopped := make(chan error, 1)
	go func() { stopped <- serve(ctx, server, listener) }()

	res, err := http.Get("http://" + listener.Addr().String())
	require.NoError(t, err)
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	assert.Equal(t, "done", string(body))
	assert.NoError(t, <-stopped)
}

func TestSecurityHeaders(t *testing.T) {
	handler := SecurityHeaders("default-src 'self'", http.NotFoundHandler())
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	for name, want := range map[string]string{
		"Content-Security-Policy": "default-src 'self'; require-trusted-types-for 'script'; trusted-types 'none'",
		"X-Content-Type-Options":  "nosniff",
		"Referrer-Policy":         "same-origin",
	} {
		assert.Equal(t, want, w.Header().Get(name), name)
	}
}

func TestSecurityHeadersAllowTrustedTypesPolicies(t *testing.T) {
	page := SecurityHeaders("default-src 'self'", http.NotFoundHandler(), "lit-html", "markup")
	mux := http.NewServeMux()
	mux.Handle("/page", page)
	handler := SecurityHeaders("default-src 'self'", mux)
	for path, want := range map[string]string{
		"/page":  "default-src 'self'; require-trusted-types-for 'script'; trusted-types lit-html markup",
		"/other": "default-src 'self'; require-trusted-types-for 'script'; trusted-types 'none'",
	} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		assert.Equal(t, []string{want}, w.Header().Values("Content-Security-Policy"), path)
	}
}
