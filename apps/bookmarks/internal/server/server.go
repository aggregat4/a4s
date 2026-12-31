package server

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5/middleware"
	"github.com/gorilla/feeds"
	"golang.org/x/text/language"
	"golang.org/x/text/message"

	"github.com/aggregat4/a4s/apps/bookmarks/internal/domain"
	"github.com/aggregat4/a4s/apps/bookmarks/internal/repository"
	"github.com/aggregat4/a4s/pkg/auth/session"
	"github.com/aggregat4/a4s/pkg/httpserver"
	"github.com/aggregat4/a4s/pkg/lang"
)

//go:embed public/views/*.html
var viewTemplates embed.FS

//go:embed public/styles.css public/reader.js public/manifest.json public/images public/pdf.js public/placesaver.js public/pdfjs
var assets embed.FS

// Pages load styles and images only from Bookmarks itself, and run no scripts,
// except for the pages of articles and PDFs.
// There is deliberately no form-action: browsers apply it to redirects too, and
// a form sent after the session ended leads to the OpenID Provider.
const contentSecurityPolicy = "default-src 'self'; script-src 'none'; object-src 'none'; " +
	"base-uri 'none'; frame-ancestors 'none'"

type Controller struct {
	Store  *repository.Store
	Config domain.Configuration

	templates *template.Template
}

// NewHandler returns the Bookmarks handler: every page needs a logged-in
// user, except the login callback, the icons and the read-later feeds. A session cookie
// that cannot be read, for example after the secret key changed, counts as
// logged out, and logging in replaces it.
func NewHandler(controller *Controller, sessions *session.Manager) http.Handler {
	return NewHandlerWithSignIn(controller, func(pages http.Handler) http.Handler {
		mux := http.NewServeMux()
		mux.Handle("GET /oidccallback", sessions.CallbackHandler())
		mux.Handle("POST /auth/logout", sessions.LogoutHandler())
		mux.Handle("/", pages)
		authenticate := sessions.OIDCMiddleware(func(r *http.Request) bool { return r.URL.Path == "/oidccallback" })
		return authenticate(sessions.WithUser(mux))
	})
}

// NewHandlerWithSignIn returns the handler with another way to sign in, such as
// the one of the browser tests. signIn wraps the pages and sets the user of
// each request with session.ContextWithUserID. Requests for what is public do
// not go through it.
func NewHandlerWithSignIn(controller *Controller, signIn func(pages http.Handler) http.Handler) http.Handler {
	controller.init()
	mux := http.NewServeMux()
	controller.routes(mux)
	signedIn := signIn(mux)
	return withMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isPublic(r) {
			mux.ServeHTTP(w, r)
			return
		}
		signedIn.ServeHTTP(w, r)
	}))
}

// withMiddleware logs each request, recovers from panics, compresses
// responses, sets the security headers and rejects cross-origin form posts. Browsers mark where a
// request comes from with Sec-Fetch-Site; without it, the Origin header must
// match the Host, which the proxy forwards.
func withMiddleware(next http.Handler) http.Handler {
	handler := http.NewCrossOriginProtection().Handler(next)
	handler = httpserver.SecurityHeaders(contentSecurityPolicy, handler)
	handler = middleware.Compress(5)(handler)
	handler = middleware.Recoverer(handler)
	return middleware.Logger(handler)
}

// serveAsset serves an embedded file. Browsers ask each time whether their copy
// is still current, so a page never shows with the styles of another version.
func serveAsset(path string) http.HandlerFunc {
	content, err := assets.ReadFile("public" + path)
	if err != nil {
		panic(err) // The files are part of the source tree.
	}
	etag := weakETag(content)
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", etag)
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeContent(w, r, path, time.Time{}, bytes.NewReader(content))
	}
}

// The worker of PDF.js reads the file. It loads fonts and WebAssembly decoders
// for some images, and nothing else.
const pdfWorkerSecurityPolicy = "default-src 'none'; connect-src 'self'; script-src 'wasm-unsafe-eval'"

// pdfAssets serves PDF.js, which scripts/update-pdfjs puts in public/pdfjs.
func pdfAssets(mux *http.ServeMux) {
	err := fs.WalkDir(assets, "public/pdfjs", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		path := strings.TrimPrefix(name, "public")
		var handler http.Handler = serveAsset(path)
		if path == "/pdfjs/pdf.worker.min.mjs" {
			handler = httpserver.SecurityHeaders(pdfWorkerSecurityPolicy, handler)
		}
		mux.Handle("GET "+path, handler)
		return nil
	})
	if err != nil {
		panic(err) // The files are part of the source tree.
	}
}

// weakETag names a version of some content. It is weak because the response may
// be compressed.
func weakETag(content []byte) string {
	return fmt.Sprintf(`W/"%x"`, sha256.Sum256(content))
}

// isPublic tells which requests need no signed-in user: the manifest, the icons
// and the read-later feeds.
func isPublic(r *http.Request) bool {
	// Browsers ask for the manifest without cookies.
	return r.URL.Path == "/manifest.json" ||
		(r.Method == http.MethodGet &&
			(strings.HasPrefix(r.URL.Path, "/feeds/") || strings.HasPrefix(r.URL.Path, "/images/")))
}

func (controller *Controller) init() {
	funcMap := template.FuncMap{
		// 11821 as 11,821
		"number": func(n int) string {
			return message.NewPrinter(language.English).Sprintf("%d", n)
		},
		"highlight": func(text string) template.HTML {
			return template.HTML(highlight(template.HTMLEscapeString(text)))
		},
	}
	controller.templates = template.Must(template.New("").Funcs(funcMap).ParseFS(viewTemplates, "public/views/*.html"))
}

func (controller *Controller) routes(mux *http.ServeMux) {
	for _, path := range []string{
		"/styles.css", "/reader.js", "/pdf.js", "/placesaver.js", "/manifest.json",
		"/images/delicious.png", "/images/icon.svg",
		"/images/icon-192.png", "/images/icon-512.png", "/images/apple-touch-icon.png",
	} {
		mux.HandleFunc("GET "+path, serveAsset(path))
	}
	pdfAssets(mux)
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/bookmarks", http.StatusFound)
	})
	mux.HandleFunc("GET /bookmarks", controller.showBookmarks)
	mux.HandleFunc("POST /bookmarks", controller.addBookmark)
	mux.HandleFunc("GET /addbookmark", controller.showAddBookmark)
	mux.HandleFunc("POST /deletebookmark", controller.deleteBookmark)
	mux.HandleFunc("GET /feeds/{id}", controller.showFeed)
	controller.articleRoutes(mux)
}

// UserForSubject finds or creates the Bookmarks user of an OIDC subject. The
// session records its id.
func UserForSubject(store *repository.Store, subject string) (string, error) {
	userId, err := store.FindOrCreateUser(subject)
	if err != nil {
		return "", err
	}
	return strconv.Itoa(userId), nil
}

// userId returns the logged-in user, whose id the session records.
func (controller *Controller) userId(r *http.Request) (int, error) {
	value, ok := session.UserIDFromContext(r.Context())
	if !ok {
		return -1, errors.New("no user in session")
	}
	return strconv.Atoi(value)
}

// render writes the page of the named template to the response.
func (controller *Controller) render(w http.ResponseWriter, status int, name string, data any) {
	if page, ok := controller.execute(w, name, data); ok {
		writePage(w, status, name, page)
	}
}

// renderIfChanged is render for a page that the browser may have a copy of
// already: when the copy is the same, it answers 304 Not Modified.
func (controller *Controller) renderIfChanged(w http.ResponseWriter, r *http.Request, name string, data any) {
	page, ok := controller.execute(w, name, data)
	if !ok {
		return
	}
	etag := weakETag(page)
	w.Header().Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	writePage(w, http.StatusOK, name, page)
}

// execute runs the named template before anything is written to the response,
// so a template error yields a clean 500 instead of a partial page.
func (controller *Controller) execute(w http.ResponseWriter, name string, data any) ([]byte, bool) {
	var buf bytes.Buffer
	if err := controller.templates.ExecuteTemplate(&buf, name, data); err != nil {
		slog.Error("Error rendering template", "template", name, "err", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return nil, false
	}
	return buf.Bytes(), true
}

func writePage(w http.ResponseWriter, status int, name string, page []byte) {
	w.Header().Set("Content-Type", "text/html; charset=UTF-8")
	w.WriteHeader(status)
	if _, err := w.Write(page); err != nil {
		slog.Warn("Error writing response", "template", name, "err", err)
	}
}

func (controller *Controller) handleInternalServerError(w http.ResponseWriter, err error) {
	slog.Error("Internal server error", "err", err)
	controller.render(w, http.StatusInternalServerError, "error-internal", nil)
}

func highlight(text string) string {
	return strings.ReplaceAll(strings.ReplaceAll(text, "{{mark}}", "<mark>"), "{{endmark}}", "</mark>")
}

type AddBookmarkPage struct {
	Bookmark domain.Bookmark
}

func (controller *Controller) showBookmarks(w http.ResponseWriter, r *http.Request) {
	userid, err := controller.userId(r)
	if err != nil {
		controller.handleInternalServerError(w, err)
		return
	}
	query := r.URL.Query()
	var direction = domain.DirectionRight
	if query.Get("direction") != "" {
		direction, err = strconv.Atoi(query.Get("direction"))
		if err != nil {
			direction = domain.DirectionRight
		}
		if direction != 0 && direction != 1 {
			direction = domain.DirectionRight
		}
	}
	var offset int64
	if direction == domain.DirectionLeft {
		offset = 0
	} else {
		offset = math.MaxInt64
	}
	if query.Get("offset") != "" {
		offset, _ = strconv.ParseInt(query.Get("offset"), 10, 64)
		// ignore error here, we'll just use the default value
	}
	var searchQuery = query.Get("q")
	bookmarks, err := controller.Store.GetBookmarks(searchQuery, direction, userid, offset, controller.Config.BookmarksPageSize)
	if err != nil {
		controller.handleInternalServerError(w, err)
		return
	}
	moreResultsLeft := len(bookmarks) == (controller.Config.BookmarksPageSize + 1)
	if moreResultsLeft {
		bookmarks = bookmarks[:len(bookmarks)-1]
	}
	if direction == domain.DirectionLeft {
		// if we are moving back in the list of bookmarks the query has given us an ascending list of them
		// we need to reverse them to satisfy the invariant of having a descending list of bookmarks
		for i, j := 0, len(bookmarks)-1; i < j; i, j = i+1, j-1 {
			bookmarks[i], bookmarks[j] = bookmarks[j], bookmarks[i]
		}
	}
	var HasLeft = true
	if /*!(direction == right && offset != 0 && len(bookmarks) == config.BookmarksPageSize) && */ offset == math.MaxInt64 || (direction == domain.DirectionLeft && !moreResultsLeft) {
		HasLeft = false
	}
	var LeftOffset int64 = 0
	if len(bookmarks) > 0 {
		LeftOffset = bookmarks[0].Created.Unix()
	}
	var HasRight = true
	if /* !(direction == left && offset != 0 && len(bookmarks) == config.BookmarksPageSize) && */ offset == 0 || (direction == domain.DirectionRight && !moreResultsLeft) {
		HasRight = false
	}
	var RightOffset int64 = math.MaxInt64
	if len(bookmarks) >= controller.Config.BookmarksPageSize {
		RightOffset = bookmarks[controller.Config.BookmarksPageSize-1].Created.Unix()
	}

	feedUrl, err := controller.feedUrl(userid)
	if err != nil {
		controller.handleInternalServerError(w, err)
		return
	}

	w.Header().Set("Cache-Control", "no-cache")
	controller.renderIfChanged(w, r, "bookmarks", domain.BookmarkSlice{
		Bookmarks:   bookmarks,
		HasLeft:     HasLeft,
		LeftOffset:  LeftOffset,
		HasRight:    HasRight,
		RightOffset: RightOffset,
		SearchQuery: searchQuery,
		RssFeedUrl:  feedUrl})
}

func (controller *Controller) feedUrl(userid int) (string, error) {
	feedId, err := controller.Store.GetOrCreateFeedIdForUser(userid)
	return controller.Config.DeliciousBookmarksBaseUrl + "/feeds/" + feedId, err
}

func (controller *Controller) showAddBookmark(w http.ResponseWriter, r *http.Request) {
	userid, err := controller.userId(r)
	if err != nil {
		controller.handleInternalServerError(w, err)
		return
	}
	query := r.URL.Query()
	url := query.Get("url")
	title := query.Get("title")
	description := query.Get("description")
	if url != "" {
		existingBookmark, err := controller.Store.FindExistingBookmark(url, userid)
		if err != nil {
			controller.handleInternalServerError(w, err)
			return
		}
		if existingBookmark != (domain.Bookmark{}) {
			controller.render(w, http.StatusOK, "addbookmark", AddBookmarkPage{Bookmark: existingBookmark})
			return
		}
	}
	controller.render(w, http.StatusOK, "addbookmark", AddBookmarkPage{Bookmark: domain.Bookmark{URL: url, Title: title, Description: description}})
}

func (controller *Controller) deleteBookmark(w http.ResponseWriter, r *http.Request) {
	userid, err := controller.userId(r)
	if err != nil {
		controller.handleInternalServerError(w, err)
		return
	}
	url := r.FormValue("url")
	if url != "" {
		err := controller.Store.DeleteBookmark(url, userid)
		if err != nil {
			controller.handleInternalServerError(w, err)
			return
		}
	}
	http.Redirect(w, r, "/bookmarks", http.StatusFound)
}

func (controller *Controller) addBookmark(w http.ResponseWriter, r *http.Request) {
	userid, err := controller.userId(r)
	if err != nil {
		controller.handleInternalServerError(w, err)
		return
	}
	url := r.FormValue("url")
	if url == "" {
		http.Error(w, "url parameter is required", http.StatusBadRequest)
		return
	}
	title := r.FormValue("title")
	description := r.FormValue("description")
	tags := r.FormValue("tags")
	private := r.FormValue("private") == "on"
	readlater := r.FormValue("readlater") == "on"
	err = controller.Store.AddOrUpdateBookmark(domain.Bookmark{URL: url, Title: title, Description: description, Tags: tags, Private: private, Readlater: readlater}, userid)
	if err != nil {
		controller.handleInternalServerError(w, err)
		return
	}
	http.Redirect(w, r, "/bookmarks", http.StatusFound)
}

func (controller *Controller) showFeed(w http.ResponseWriter, r *http.Request) {
	feedId := r.PathValue("id")
	userId, err := controller.Store.FindUserIdForFeedId(feedId)
	if err != nil {
		slog.Info("Feed not found", "feedId", feedId, "err", err)
		// this is not entirely correct, we are returning 404 for all errors, but we may
		// also get a random database error, and we do not cleanly distinguish between
		// those and not finding the ID
		http.Error(w, "feed with id "+feedId+" not found", http.StatusNotFound)
		return
	}
	cutoff := time.Now().AddDate(0, -controller.Config.MonthsToAddToFeed, 0).Unix()
	readLaterBookmarks, err := controller.Store.FindReadLaterBookmarksWithContent(userId, controller.Config.MaxContentDownloadAttempts, cutoff)
	if err != nil {
		controller.handleInternalServerError(w, err)
		return
	}
	feed := &feeds.Feed{
		Title:       "Delicious Read Later Bookmarks",
		Link:        &feeds.Link{Href: controller.Config.DeliciousBookmarksBaseUrl + "/feeds/" + feedId},
		Description: "RSS feed generated of all your delicious bookmarks marked as read later.",
		Created:     time.Now(),
	}

	for _, readLaterBookmark := range readLaterBookmarks {
		if readLaterBookmark.SuccessfullyRetrieved {
			item := &feeds.Item{
				Title:   readLaterBookmark.Title,
				Link:    &feeds.Link{Href: readLaterBookmark.Url},
				Content: lang.IfElse(domain.IsHtml(readLaterBookmark.ContentType), readLaterBookmark.Content, "Content is not HTML."),
				Id:      readLaterBookmark.Url + "#" + strconv.FormatInt(readLaterBookmark.RetrievalTime.Unix(), 10),
				Author:  &feeds.Author{Name: readLaterBookmark.Byline},
				Created: readLaterBookmark.RetrievalTime,
			}
			feed.Add(item)
		}
	}

	rss, err := feed.ToRss()
	if err != nil {
		controller.handleInternalServerError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/rss+xml")
	_, _ = w.Write([]byte(rss))
}
