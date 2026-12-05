// Command server serves the Notes app.
//
// Configuration comes from the environment:
//
//	PORT              the port to listen on (default 8080)
//	NOTES_STATIC_DIR  serve the client from this directory instead of the
//	                  one built into the binary, such as client/dist/app
package main

import (
	"context"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/aggregat4/a4s/apps/notes/server/internal/web"
	"github.com/aggregat4/a4s/pkg/env"
)

// Set at release time with -ldflags "-X main.version=…".
var version = "dev"

func main() {
	port := env.GetIntFromEnv("PORT", 8080)
	client := web.Embedded()
	if dir := os.Getenv("NOTES_STATIC_DIR"); dir != "" {
		client = os.DirFS(dir)
		log.Printf("serving the client from %s", dir)
	}
	if err := run(port, client); err != nil {
		log.Fatal(err)
	}
}

func run(port int, client fs.FS) error {
	handler, err := web.NewHandler(client, version)
	if err != nil {
		return err
	}
	server := &http.Server{
		Addr:              ":" + strconv.Itoa(port),
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	errs := make(chan error, 1)
	go func() {
		log.Printf("notes %s listening on %s", version, server.Addr)
		errs <- server.ListenAndServe()
	}()
	select {
	case err := <-errs:
		return err
	case <-ctx.Done():
	}
	log.Printf("shutting down")
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdown); err != nil {
		return err
	}
	if err := <-errs; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
