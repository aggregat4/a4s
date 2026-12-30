package server

import (
	"encoding/json"
	"html/template"
	"mime"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/aggregat4/a4s/apps/bookmarks/internal/article"
	"github.com/aggregat4/a4s/apps/bookmarks/internal/domain"
	"github.com/aggregat4/a4s/pkg/httpserver"
)

// The reading list shows this many read articles. The bookmarks lead to the
// others.
const maxReadArticles = 50

// More than any PDF has.
const maxPdfPages = 1_000_000

// The article page is the only one that runs a script, which keeps the place.
const articleSecurityPolicy = "default-src 'self'; script-src 'self'; object-src 'none'; " +
	"base-uri 'none'; frame-ancestors 'none'"

// The page of a PDF runs PDF.js too, which makes images of parts of the file.
const pdfSecurityPolicy = articleSecurityPolicy + "; img-src 'self' blob: data:; font-src 'self' data:"

// Images come from anywhere, and an SVG is a document that can have scripts.
const imageSecurityPolicy = "default-src 'none'; style-src 'unsafe-inline'; sandbox"

// The order of the unread articles is remembered in the browser, so that it is
// still there after reading one.
const (
	orderCookie = "bookmarks_readlater_order"
	newestFirst = "newest"
	oldestFirst = "oldest"
)

type readingListPage struct {
	Started, Unread, Read []domain.Article
	Downloads             domain.Downloads
	OldestFirst           bool
	RssFeedUrl            string
}

type downloadsPage struct {
	domain.Downloads
	RssFeedUrl string
}

type articlePage struct {
	Article domain.Article
	Text    template.HTML
}

func (controller *Controller) articleRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /readlater", controller.showReadingList)
	mux.HandleFunc("GET /readlater/downloads", controller.showDownloads)
	mux.HandleFunc("POST /readlater/downloads", controller.retryFailedDownloads)
	mux.HandleFunc("POST /articles/{id}/download", controller.retryDownload)
	mux.Handle("GET /articles/{id}", httpserver.SecurityHeaders(articleSecurityPolicy, http.HandlerFunc(controller.showArticle)))
	mux.Handle("GET /articles/{id}/images/{image}", httpserver.SecurityHeaders(imageSecurityPolicy, http.HandlerFunc(controller.showImage)))
	mux.HandleFunc("GET /articles/{id}/pdf", controller.sendPdf)
	mux.HandleFunc("POST /articles/{id}/pages", controller.savePages)
	mux.HandleFunc("GET /articles/{id}/position", controller.showPosition)
	mux.HandleFunc("POST /articles/{id}/position", controller.savePosition)
	mux.HandleFunc("POST /articles/{id}/read", controller.markArticle)
}

func (controller *Controller) showReadingList(w http.ResponseWriter, r *http.Request) {
	userid, err := controller.userId(r)
	if err != nil {
		controller.handleInternalServerError(w, err)
		return
	}
	articles, err := controller.Store.FindArticles(userid, controller.Config.MaxContentDownloadAttempts, maxReadArticles)
	if err != nil {
		controller.handleInternalServerError(w, err)
		return
	}
	page := readingListPage{}
	page.RssFeedUrl, err = controller.feedUrl(userid)
	if err != nil {
		controller.handleInternalServerError(w, err)
		return
	}
	for _, article := range articles {
		switch {
		case article.Read:
			page.Read = append(page.Read, article)
		case article.Position > 0:
			page.Started = append(page.Started, article)
		default:
			page.Unread = append(page.Unread, article)
		}
	}
	page.Downloads = domain.DownloadsOf(slices.Concat(page.Started, page.Unread))
	page.OldestFirst = readingOrder(w, r) == oldestFirst
	if page.OldestFirst {
		slices.Reverse(page.Unread)
	}
	// Going back from an article shows the list as it is now.
	w.Header().Set("Cache-Control", "no-store")
	controller.render(w, http.StatusOK, "readlater", page)
}

// showDownloads shows which unread articles are not downloaded.
func (controller *Controller) showDownloads(w http.ResponseWriter, r *http.Request) {
	userid, err := controller.userId(r)
	if err != nil {
		controller.handleInternalServerError(w, err)
		return
	}
	unread, err := controller.Store.FindArticles(userid, controller.Config.MaxContentDownloadAttempts, 0)
	if err != nil {
		controller.handleInternalServerError(w, err)
		return
	}
	page := downloadsPage{Downloads: domain.DownloadsOf(unread)}
	page.RssFeedUrl, err = controller.feedUrl(userid)
	if err != nil {
		controller.handleInternalServerError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	controller.render(w, http.StatusOK, "downloads", page)
}

func (controller *Controller) retryDownload(w http.ResponseWriter, r *http.Request) {
	if controller.updateArticle(w, r, controller.Store.RetryDownload) {
		http.Redirect(w, r, "/readlater/downloads", http.StatusSeeOther)
	}
}

func (controller *Controller) retryFailedDownloads(w http.ResponseWriter, r *http.Request) {
	userid, err := controller.userId(r)
	if err == nil {
		err = controller.Store.RetryFailedDownloads(userid, controller.Config.MaxContentDownloadAttempts)
	}
	if err != nil {
		controller.handleInternalServerError(w, err)
		return
	}
	http.Redirect(w, r, "/readlater/downloads", http.StatusSeeOther)
}

// readingOrder returns the order that the request asks for, and remembers it, or
// else the one that was asked for last.
func readingOrder(w http.ResponseWriter, r *http.Request) string {
	order := r.FormValue("order")
	if order == newestFirst || order == oldestFirst {
		http.SetCookie(w, &http.Cookie{
			Name:     orderCookie,
			Value:    order,
			Path:     "/readlater",
			MaxAge:   365 * 24 * 60 * 60,
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
		})
		return order
	}
	if cookie, err := r.Cookie(orderCookie); err == nil {
		return cookie.Value
	}
	return newestFirst
}

func (controller *Controller) showArticle(w http.ResponseWriter, r *http.Request) {
	stored, content, ok := controller.findArticle(w, r)
	if !ok {
		return
	}
	page := articlePage{Article: stored}
	if stored.HasPdf {
		w.Header().Set("Cache-Control", "no-store")
		httpserver.SecurityHeaders(pdfSecurityPolicy, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			controller.render(w, http.StatusOK, "pdf", page)
		}), "pdf-worker").ServeHTTP(w, r)
		return
	}
	if stored.Readable() {
		images, err := controller.Store.GetArticleImages(stored.Id)
		if err != nil {
			controller.handleInternalServerError(w, err)
			return
		}
		text, err := article.WithStoredImages(content, images)
		if err != nil {
			controller.handleInternalServerError(w, err)
			return
		}
		// The crawler sanitised it.
		page.Text = template.HTML(text)
	}
	// The page contains the place, which changes all the time.
	w.Header().Set("Cache-Control", "no-store")
	controller.render(w, http.StatusOK, "article", page)
}

func (controller *Controller) showImage(w http.ResponseWriter, r *http.Request) {
	userid, err := controller.userId(r)
	if err != nil {
		controller.handleInternalServerError(w, err)
		return
	}
	articleId, articleErr := strconv.ParseInt(r.PathValue("id"), 10, 64)
	imageId, imageErr := strconv.ParseInt(r.PathValue("image"), 10, 64)
	if articleErr != nil || imageErr != nil {
		http.NotFound(w, r)
		return
	}
	image, found, err := controller.Store.GetImage(userid, articleId, imageId)
	if err != nil {
		controller.handleInternalServerError(w, err)
		return
	}
	if !found {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", image.ContentType)
	// A stored image never changes.
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	_, _ = w.Write(image.Data)
}

// sendPdf sends the file that the page of a PDF shows, and that its download
// link saves.
func (controller *Controller) sendPdf(w http.ResponseWriter, r *http.Request) {
	stored, _, ok := controller.findArticle(w, r)
	if !ok {
		return
	}
	// findArticle has checked whose it is.
	data, found, err := controller.Store.GetPdf(stored.Id)
	if err != nil {
		controller.handleInternalServerError(w, err)
		return
	}
	if !found {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", domain.PdfType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": pdfName(stored.Url)}))
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	// A stored PDF never changes.
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	_, _ = w.Write(data)
}

// pdfName is the name of the file at an address.
func pdfName(address string) string {
	name := "article"
	if parsed, err := url.Parse(address); err == nil {
		if base := path.Base(parsed.Path); base != "." && base != "/" {
			name = base
		}
	}
	if !strings.EqualFold(path.Ext(name), ".pdf") {
		name += ".pdf"
	}
	return name
}

func (controller *Controller) showPosition(w http.ResponseWriter, r *http.Request) {
	stored, _, ok := controller.findArticle(w, r)
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]int{"position": stored.Position})
}

func (controller *Controller) savePosition(w http.ResponseWriter, r *http.Request) {
	position, err := strconv.Atoi(r.FormValue("position"))
	if err != nil || position < 0 {
		http.Error(w, "position must be a number from 0", http.StatusBadRequest)
		return
	}
	if controller.updateArticle(w, r, func(userid int, id int64) (bool, error) {
		return controller.Store.SetArticlePosition(userid, id, position)
	}) {
		w.WriteHeader(http.StatusNoContent)
	}
}

func (controller *Controller) savePages(w http.ResponseWriter, r *http.Request) {
	pages, err := strconv.Atoi(r.FormValue("pages"))
	if err != nil || pages < 1 || pages > maxPdfPages {
		http.Error(w, "pages must be a number from 1", http.StatusBadRequest)
		return
	}
	if controller.updateArticle(w, r, func(userid int, id int64) (bool, error) {
		return controller.Store.SetPdfPages(userid, id, pages)
	}) {
		w.WriteHeader(http.StatusNoContent)
	}
}

func (controller *Controller) markArticle(w http.ResponseWriter, r *http.Request) {
	read, err := strconv.ParseBool(r.FormValue("read"))
	if err != nil {
		http.Error(w, "read must be true or false", http.StatusBadRequest)
		return
	}
	if controller.updateArticle(w, r, func(userid int, id int64) (bool, error) {
		return controller.Store.SetArticleRead(userid, id, read)
	}) {
		http.Redirect(w, r, "/readlater", http.StatusSeeOther)
	}
}

// findArticle returns the article that the path names. If it returns false, it
// has answered the request.
func (controller *Controller) findArticle(w http.ResponseWriter, r *http.Request) (article domain.Article, content string, ok bool) {
	userid, err := controller.userId(r)
	if err != nil {
		controller.handleInternalServerError(w, err)
		return article, "", false
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return article, "", false
	}
	article, content, found, err := controller.Store.GetArticle(userid, id, controller.Config.MaxContentDownloadAttempts)
	if err != nil {
		controller.handleInternalServerError(w, err)
		return article, "", false
	}
	if !found {
		http.NotFound(w, r)
	}
	return article, content, found
}

// updateArticle changes the article that the path names. If it returns false,
// it has answered the request.
func (controller *Controller) updateArticle(w http.ResponseWriter, r *http.Request, update func(userid int, id int64) (bool, error)) bool {
	userid, err := controller.userId(r)
	if err != nil {
		controller.handleInternalServerError(w, err)
		return false
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return false
	}
	found, err := update(userid, id)
	if err != nil {
		controller.handleInternalServerError(w, err)
		return false
	}
	if !found {
		http.NotFound(w, r)
	}
	return found
}
