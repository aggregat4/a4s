package server

import (
	"context"
	"crypto/subtle"
	"embed"
	"github.com/aggregat4/a4s/apps/idp/internal/cleanup"
	"github.com/aggregat4/a4s/apps/idp/internal/domain"
	"github.com/aggregat4/a4s/apps/idp/internal/logging"
	"github.com/aggregat4/a4s/apps/idp/internal/repository"
	"github.com/aggregat4/a4s/apps/idp/pkg/email"
	"github.com/aggregat4/a4s/pkg/httpserver"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

// Context key types to avoid string collisions
type contextKey string

const (
	clientIDContextKey contextKey = "client_id"
)

type Controller struct {
	Store           *repository.Store
	Config          domain.Configuration
	EmailService    email.EmailSender
	CaptchaVerifier CaptchaVerifier
}

var logger = logging.ForComponent("server")

const ContentTypeJson = "application/json;charset=UTF-8"

//go:embed views/*.html
var viewFiles embed.FS

//go:embed public/styles/*.css
var styles embed.FS

//go:embed public/scripts/*.js
var scripts embed.FS

//go:embed public/images/*.svg
var images embed.FS

// RunServer serves the provider and runs its cleanup job until the context ends.
func RunServer(ctx context.Context, controller Controller) error {
	ctx, stop := context.WithCancel(ctx)
	cleanupDone := make(chan struct{})
	go func() {
		defer close(cleanupDone)
		cleanup.NewCleanupJob(controller.Store, controller.Config).Run(ctx)
	}()
	defer func() {
		stop()
		<-cleanupDone
	}()
	return httpserver.Run(ctx, httpserver.New(":"+strconv.Itoa(controller.Config.ServerPort), InitServer(controller)))
}

// InitServer initializes the Chi router with all routes and middleware
func InitServer(controller Controller) http.Handler {
	r := chi.NewRouter()

	// Middleware
	r.Use(loggingMiddleware)
	r.Use(middleware.Recoverer)
	r.Use(middleware.Compress(5))
	r.Use(controller.basicAuthMiddleware)
	// Reject cross-origin requests that change data. Browsers mark where a
	// request comes from with Sec-Fetch-Site; without it, Origin must match
	// the Host. Relying parties call the token and revocation endpoints from
	// their servers, where client authentication protects them.
	crossOriginProtection := http.NewCrossOriginProtection()
	crossOriginProtection.AddInsecureBypassPattern("/token")
	crossOriginProtection.AddInsecureBypassPattern("/revoke")
	r.Use(crossOriginProtection.Handler)

	// Static files
	stylesServer := http.FileServer(http.FS(styles))
	r.Handle("/public/styles/*", stylesServer)
	scriptsServer := http.FileServer(http.FS(scripts))
	r.Handle("/public/scripts/*", scriptsServer)
	imagesServer := http.FileServer(http.FS(images))
	r.Handle("/public/images/*", imagesServer)

	// Routes
	r.Get("/", controller.LandingPageHandler)
	r.Get("/status", controller.StatusHandler)

	r.Get("/.well-known/openid-configuration", controller.OpenIdConfigurationHandler)
	r.Get("/.well-known/jwks.json", controller.JwksHandler)

	r.Get("/authorize", controller.AuthorizeHandler)
	r.Post("/authorize", controller.AuthorizeHandler)

	r.Get("/login", controller.LoginHandler)
	r.Post("/login", controller.LoginHandler)

	r.Post("/token", controller.TokenHandler)
	r.Post("/revoke", controller.RevokeHandler)

	// The captcha widget needs the policy in captcha-policy.js. No other page
	// may create one.
	captcha := r.With(func(next http.Handler) http.Handler {
		return httpserver.SecurityHeaders(contentSecurityPolicy, next, "default")
	})
	captcha.Get("/register", controller.ShowRegisterPageHandler)
	captcha.Post("/register", controller.RegisterHandler)

	r.Get("/verify", controller.ShowVerificationPageHandler)
	r.Post("/verify", controller.VerifyHandler)

	r.Get("/forgot-password", controller.ShowForgotPasswordPageHandler)
	r.Post("/forgot-password", controller.ForgotPasswordHandler)
	r.Get("/reset-password", controller.ShowResetPasswordPageHandler)
	r.Post("/reset-password", controller.ResetPasswordHandler)

	r.Get("/delete-account", controller.ShowDeleteAccountPageHandler)
	r.Post("/delete-account", controller.DeleteAccountHandler)
	r.Get("/verify-delete", controller.ShowVerifyDeletePageHandler)
	r.Post("/verify-delete", controller.VerifyDeleteHandler)

	return httpserver.SecurityHeaders(contentSecurityPolicy, r)
}

// renderTemplate renders an HTML template
func (controller *Controller) renderTemplate(w http.ResponseWriter, templateName string, data any, statusCode int) error {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(statusCode)
	tmpl := template.Must(template.New("").ParseFS(viewFiles, "views/*.html"))
	// Use base name without .html extension for execution
	baseName := templateName
	if before, ok := strings.CutSuffix(templateName, ".html"); ok {
		baseName = before
	}
	err := tmpl.ExecuteTemplate(w, baseName, data)
	if err != nil {
		logger.Error("Template execution failed {TemplateName} {Error}", baseName, err)
		return err
	}
	return nil
}

// Pages load scripts, styles and images only from the provider itself, and no
// other site may show them in a frame. The captcha widget adds a style element
// and runs a worker from a blob. There is deliberately no form-action: browsers
// apply it to redirects too, and the login form ends at the client's address.
const contentSecurityPolicy = "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; " +
	"worker-src 'self' blob:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'"

// loggingMiddleware logs all requests. It leaves out the query string, which
// can hold the secrets of emailed links.
func loggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Create a response writer wrapper to capture status
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)

		next.ServeHTTP(ww, r)

		logging.Info(logger, "Request completed method={Method} path={Path} status={Status} bytesWritten={BytesWritten}",
			r.Method,
			r.URL.Path,
			ww.Status(),
			ww.BytesWritten(),
		)
	})
}

// basicAuthMiddleware adds basic authentication for token endpoint
func (controller *Controller) basicAuthMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Skip basic auth for non-token endpoints
		if r.URL.Path != "/token" && r.URL.Path != "/revoke" {
			next.ServeHTTP(w, r)
			return
		}

		username, password, basicAuthOk := r.BasicAuth()
		client, clientExists := controller.Config.RegisteredClients[domain.ClientId(username)]

		decodedUsername, err := url.QueryUnescape(username)
		if err != nil {
			decodedUsername = ""
		}
		decodedPassword, err := url.QueryUnescape(password)
		if err != nil {
			decodedPassword = ""
		}

		if !clientExists || !basicAuthOk {
			// make sure we nevertheless compare the username and password to make timing attacks harder
			subtle.ConstantTimeCompare([]byte(decodedUsername), []byte("this is not a valid client id"))
			subtle.ConstantTimeCompare([]byte(decodedPassword), []byte("this is not a valid client secret"))
			w.Header().Set("WWW-Authenticate", `Basic realm="Restricted"`)
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		if subtle.ConstantTimeCompare([]byte(decodedUsername), []byte(client.Id)) == 1 &&
			subtle.ConstantTimeCompare([]byte(decodedPassword), []byte(client.BasicAuthSecret)) == 1 {
			// Add client_id to request context to indicate that the client is authenticated
			ctx := context.WithValue(r.Context(), clientIDContextKey, username)
			next.ServeHTTP(w, r.WithContext(ctx))
			return
		} else {
			w.Header().Set("WWW-Authenticate", `Basic realm="Restricted"`)
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
	})
}
