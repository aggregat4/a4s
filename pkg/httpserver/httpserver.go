// Package httpserver runs an application's HTTP server: with timeouts, so
// that slow or silent clients cannot hold connections forever, with a
// shutdown that lets running requests finish, and with security headers.
package httpserver

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"strings"
	"time"
)

// shutdownTimeout is less than the 30 seconds after which systemd kills a
// service that does not stop.
const shutdownTimeout = 20 * time.Second

// New returns a server for the handler. A request has a minute in all; a
// handler that needs longer, such as an event stream, moves its deadlines
// with an http.ResponseController.
func New(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       time.Minute,
		WriteTimeout:      time.Minute,
		IdleTimeout:       2 * time.Minute,
	}
}

// Run listens on the server's address and serves until the context ends. Then
// it takes no new requests and returns when the running ones are done.
func Run(ctx context.Context, server *http.Server) error {
	listener, err := net.Listen("tcp", server.Addr)
	if err != nil {
		return err
	}
	log.Printf("listening on %s", listener.Addr())
	return serve(ctx, server, listener)
}

func serve(ctx context.Context, server *http.Server, listener net.Listener) error {
	failed := make(chan error, 1)
	go func() { failed <- server.Serve(listener) }()
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	if err := server.Shutdown(shutdown); err != nil {
		return err
	}
	if err := <-failed; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// SecurityHeaders adds the application's Content-Security-Policy to every
// response, and keeps browsers from guessing content types and from telling
// other sites which page a request came from.
//
// It also turns on Trusted Types: a script cannot pass a plain string to an
// API that makes markup or code of it, such as innerHTML. Only values made by
// a named Trusted Types policy may be passed, and scripts may create only the
// policies named here. Without names there are none. A handler inside next can
// be wrapped again to allow other policies for its pages.
func SecurityHeaders(contentSecurityPolicy string, next http.Handler, trustedTypesPolicies ...string) http.Handler {
	allowed := "'none'"
	if len(trustedTypesPolicies) > 0 {
		allowed = strings.Join(trustedTypesPolicies, " ")
	}
	contentSecurityPolicy += "; require-trusted-types-for 'script'; trusted-types " + allowed
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}
