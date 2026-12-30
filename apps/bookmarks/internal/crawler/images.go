package crawler

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log"
	"mime"
	"net/http"

	"github.com/aggregat4/a4s/apps/bookmarks/internal/article"
	"github.com/aggregat4/a4s/apps/bookmarks/internal/domain"
	"github.com/aggregat4/a4s/apps/bookmarks/internal/repository"
	_ "golang.org/x/image/webp"
)

const (
	maxImagesPerArticle = 100
	maxImagesPerRun     = 200
)

// examineArticles records the length and the images of the articles whose text
// was saved since the last time.
func examineArticles(store *repository.Store) error {
	ids, err := store.FindUnexaminedArticles()
	if err != nil {
		return err
	}
	for _, id := range ids {
		content, err := store.GetArticleContent(id)
		if err != nil {
			return err
		}
		contents, err := article.Examine(content)
		if err != nil {
			log.Printf("Error reading the text of article %d: %s", id, err)
		}
		contents.Images = contents.Images[:min(len(contents.Images), maxImagesPerArticle)]
		if err := store.SaveArticleContents(id, contents); err != nil {
			return err
		}
	}
	return nil
}

// downloadImages stores copies of the images that are missing one.
func downloadImages(ctx context.Context, store *repository.Store, client *http.Client, config domain.Configuration) error {
	waiting, err := store.GetImagesToDownload(config.MaxContentDownloadAttempts, maxImagesPerRun)
	if err != nil {
		return err
	}
	for _, waitingImage := range waiting {
		stored, err := downloadImage(ctx, waitingImage.Url, client, config.MaxImageSizeBytes)
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			log.Printf("Error downloading image '%s': %s", waitingImage.Url, err)
			err = store.MarkImageAsFailed(waitingImage.Id)
		} else {
			err = store.SaveImage(waitingImage.Id, stored)
		}
		if err != nil {
			log.Printf("Error saving the download of image '%s': %s", waitingImage.Url, err)
		}
	}
	return nil
}

func downloadImage(ctx context.Context, address string, client *http.Client, maxBytes int) (domain.StoredImage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return domain.StoredImage{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return domain.StoredImage{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return domain.StoredImage{}, fmt.Errorf("the server answered %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, int64(maxBytes)+1))
	if err != nil {
		return domain.StoredImage{}, err
	}
	if len(data) > maxBytes {
		return domain.StoredImage{}, fmt.Errorf("it is larger than %d bytes", maxBytes)
	}
	contentType := imageType(data, resp.Header.Get("Content-Type"))
	if contentType == "" {
		return domain.StoredImage{}, errors.New("it is not an image that browsers show")
	}
	result := domain.StoredImage{ContentType: contentType, Data: data}
	// Without a known size the page still shows it.
	if size, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
		result.Width, result.Height = size.Width, size.Height
	}
	return result, nil
}

// imageType returns the media type of an image, or "" if it is something else.
// It goes by the data. Only SVG, which has no signature, needs the type that
// the server gives.
func imageType(data []byte, declared string) string {
	switch detected := http.DetectContentType(data); detected {
	case "image/jpeg", "image/png", "image/gif", "image/webp":
		return detected
	}
	if len(data) >= 12 && (string(data[4:12]) == "ftypavif" || string(data[4:12]) == "ftypavis") {
		return "image/avif"
	}
	if mediaType, _, err := mime.ParseMediaType(declared); err == nil && mediaType == "image/svg+xml" {
		return mediaType
	}
	return ""
}
