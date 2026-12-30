// Command server runs Bookmarks for the browser tests. The user is the
// a4_dev_user cookie, so that every test has a user of its own, and tests add
// their articles with POST /test/articles instead of downloading them.
//
// It listens on the port that PORT names and keeps its database in a temporary
// directory, which it deletes when it is stopped.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/aggregat4/a4s/apps/bookmarks/internal/article"
	"github.com/aggregat4/a4s/apps/bookmarks/internal/domain"
	"github.com/aggregat4/a4s/apps/bookmarks/internal/repository"
	"github.com/aggregat4/a4s/apps/bookmarks/internal/server"
	"github.com/aggregat4/a4s/pkg/auth/session"
	"github.com/aggregat4/a4s/pkg/httpserver"
)

const downloadAttempts = 1

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	dir, err := os.MkdirTemp("", "a4-bookmarks-e2e.")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	var store repository.Store
	if err := store.InitAndVerifyDb(filepath.Join(dir, "bookmarks.db")); err != nil {
		return err
	}
	defer store.Close()

	pages := server.NewHandlerWithSignIn(&server.Controller{Store: &store, Config: domain.Configuration{
		MaxContentDownloadAttempts: downloadAttempts,
		MonthsToAddToFeed:          6,
		BookmarksPageSize:          50,
	}}, func(pages http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			user, err := userOf(&store, r)
			if err != nil {
				http.Error(w, err.Error(), http.StatusUnauthorized)
				return
			}
			pages.ServeHTTP(w, r.WithContext(session.ContextWithUserID(r.Context(), strconv.Itoa(user))))
		})
	})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(http.ResponseWriter, *http.Request) {})
	mux.Handle("POST /test/articles", &articles{store: &store})
	mux.Handle("/", pages)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return httpserver.Run(ctx, httpserver.New("localhost:"+os.Getenv("PORT"), mux))
}

func userOf(store *repository.Store, r *http.Request) (int, error) {
	cookie, err := r.Cookie(session.DevUserCookie)
	if err != nil {
		return 0, err
	}
	return store.FindOrCreateUser(cookie.Value)
}

// articles does what the crawler does, with the text or PDF from the request. An image
// is stored if its address contains "stored". The download can also fail.
type articles struct {
	store *repository.Store
	mu    sync.Mutex
}

func (a *articles) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	id, err := a.add(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	_, _ = fmt.Fprint(w, id)
}

func (a *articles) add(r *http.Request) (uint64, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var request struct {
		URL, Title, Content string
		Pdf                 []byte
		Failed              bool
	}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		return 0, err
	}
	user, err := userOf(a.store, r)
	if err != nil {
		return 0, err
	}
	if err := a.store.AddOrUpdateBookmark(domain.Bookmark{URL: request.URL, Title: request.Title, Readlater: true}, user); err != nil {
		return 0, err
	}
	candidates, err := a.store.FindFeedCandidates()
	if err != nil {
		return 0, err
	}
	for _, candidate := range candidates {
		if err := a.store.SaveFeedCandidate(candidate); err != nil {
			return 0, err
		}
	}
	// Not the articles that wait for a download: other tests leave some there.
	stored, err := a.store.FindArticles(user, downloadAttempts, 0)
	if err != nil {
		return 0, err
	}
	index := slices.IndexFunc(stored, func(article domain.Article) bool { return article.Url == request.URL })
	if index < 0 || stored[index].Finished {
		return 0, fmt.Errorf("%s is an article already", request.URL)
	}
	id := uint64(stored[index].Id)
	if request.Failed {
		return id, a.store.MarkBookmarkAsFailedToDownload(id, downloadAttempts, time.Now())
	}
	download := domain.ReadLaterBookmarkWithContent{RetrievalTime: time.Now(), Pdf: request.Pdf}
	if request.Pdf != nil {
		download.ContentType = domain.PdfType
	}
	if err := a.store.SaveBookmarkContent(id, download, request.Content, 1); err != nil {
		return 0, err
	}
	contents, err := article.Examine(request.Content)
	if err != nil {
		return 0, err
	}
	if err := a.store.SaveArticleContents(int64(id), contents); err != nil {
		return 0, err
	}
	return id, a.storeImages()
}

func (a *articles) storeImages() error {
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewGray(image.Rect(0, 0, 1200, 800))); err != nil {
		return err
	}
	waiting, err := a.store.GetImagesToDownload(downloadAttempts, 100)
	if err != nil {
		return err
	}
	for _, waitingImage := range waiting {
		if strings.Contains(waitingImage.Url, "stored") {
			err = a.store.SaveImage(waitingImage.Id, domain.StoredImage{ContentType: "image/png", Width: 1200, Height: 800, Data: picture.Bytes()})
		} else {
			err = a.store.MarkImageAsFailed(waitingImage.Id, downloadAttempts, time.Now())
		}
		if err != nil {
			return err
		}
	}
	return nil
}
