package repository

import (
	"database/sql"
	"errors"

	"github.com/aggregat4/a4s/apps/bookmarks/internal/article"
	"github.com/aggregat4/a4s/apps/bookmarks/internal/domain"
)

// FindUnexaminedArticles returns the ids of the articles that have a text but
// no SaveArticleContents yet.
func (store *Store) FindUnexaminedArticles() ([]int64, error) {
	rows, err := store.db.Query("SELECT id FROM read_later WHERE content IS NOT NULL AND text_length IS NULL")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (store *Store) GetArticleContent(id int64) (string, error) {
	var content string
	err := store.db.QueryRow("SELECT content FROM read_later WHERE id = ?", id).Scan(&content)
	return content, err
}

// SaveArticleContents records the length of an article, and its images as ones
// to download.
func (store *Store) SaveArticleContents(id int64, contents article.Contents) error {
	tx, err := store.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("UPDATE read_later SET text_length = ?, words = ? WHERE id = ?", contents.Length, contents.Words, id); err != nil {
		return err
	}
	for _, address := range contents.Images {
		if _, err := tx.Exec("INSERT INTO article_images (article_id, url) SELECT id, ? FROM read_later WHERE id = ?", address, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// GetImagesToDownload returns images without a stored copy that had less than
// maxAttempts downloads, those of the latest articles first.
func (store *Store) GetImagesToDownload(maxAttempts, limit int) ([]domain.WaitingImage, error) {
	rows, err := store.db.Query(`
		SELECT i.id, i.url
		FROM article_images i
		JOIN read_later rl ON rl.id = i.article_id
		JOIN bookmarks b ON b.id = rl.bookmark_id
		WHERE i.data IS NULL AND i.attempts < ? AND b.readlater = 1
		ORDER BY rl.added DESC, i.id
		LIMIT ?`, maxAttempts, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var images []domain.WaitingImage
	for rows.Next() {
		var image domain.WaitingImage
		if err := rows.Scan(&image.Id, &image.Url); err != nil {
			return nil, err
		}
		images = append(images, image)
	}
	return images, rows.Err()
}

func (store *Store) MarkImageAsFailed(id int64) error {
	_, err := store.db.Exec("UPDATE article_images SET attempts = attempts + 1 WHERE id = ?", id)
	return err
}

func (store *Store) SaveImage(id int64, image domain.StoredImage) error {
	_, err := store.db.Exec("UPDATE article_images SET attempts = attempts + 1, content_type = ?, width = ?, height = ?, data = ? WHERE id = ?",
		image.ContentType, image.Width, image.Height, image.Data, id)
	return err
}

// GetImage returns a stored image of one of the user's articles, or false.
func (store *Store) GetImage(userId int, articleId, imageId int64) (domain.StoredImage, bool, error) {
	var image domain.StoredImage
	err := store.db.QueryRow(`
		SELECT i.content_type, i.width, i.height, i.data
		FROM article_images i JOIN read_later rl ON rl.id = i.article_id
		WHERE rl.user_id = ? AND rl.id = ? AND i.id = ? AND i.data IS NOT NULL`, userId, articleId, imageId).
		Scan(&image.ContentType, &image.Width, &image.Height, &image.Data)
	if errors.Is(err, sql.ErrNoRows) {
		return image, false, nil
	}
	return image, err == nil, err
}
