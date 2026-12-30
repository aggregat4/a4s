package repository

import (
	"cmp"
	"database/sql"
	"errors"
	"fmt"
	"time"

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
// maxAttempts downloads and whose next one is due, those of the latest articles
// first.
func (store *Store) GetImagesToDownload(maxAttempts, limit int) ([]domain.WaitingImage, error) {
	rows, err := store.db.Query(`
		SELECT i.id, i.url, b.url, i.attempts
		FROM article_images i
		JOIN read_later rl ON rl.id = i.article_id
		JOIN bookmarks b ON b.id = rl.bookmark_id
		WHERE i.data IS NULL AND i.attempts < ? AND i.next_attempt <= ? AND b.readlater = 1
		ORDER BY rl.added DESC, i.id
		LIMIT ?`, maxAttempts, time.Now().Unix(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var images []domain.WaitingImage
	for rows.Next() {
		var image domain.WaitingImage
		if err := rows.Scan(&image.Id, &image.Url, &image.ArticleUrl, &image.Attempts); err != nil {
			return nil, err
		}
		images = append(images, image)
	}
	return images, rows.Err()
}

// MarkImageAsFailed records how many attempts there were, and that the next one
// has to wait.
func (store *Store) MarkImageAsFailed(id int64, attempts int, next time.Time) error {
	_, err := store.db.Exec("UPDATE article_images SET attempts = ?, next_attempt = ? WHERE id = ?", attempts, next.Unix(), id)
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

// GetPdf returns the PDF of an article, or false if it is not one.
func (store *Store) GetPdf(articleId int64) ([]byte, bool, error) {
	var data []byte
	err := store.db.QueryRow("SELECT data FROM article_pdfs WHERE article_id = ?", articleId).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	return data, err == nil, err
}

const articleColumns = `
	rl.id, b.url, COALESCE(b.title, ''), COALESCE(rl.title, ''), COALESCE(rl.byline, ''), COALESCE(rl.content_type, ''),
	COALESCE(rl.content, '') <> '', EXISTS (SELECT 1 FROM article_pdfs p WHERE p.article_id = rl.id), rl.content IS NOT NULL, rl.retrieval_attempt_count >= ?, rl.retrieval_attempt_count, rl.next_attempt,
	COALESCE(rl.words, 0), COALESCE(rl.text_length, 0), rl.position, rl.read_at IS NOT NULL, rl.added`

func scanArticle(scan func(...any) error, more ...any) (domain.Article, error) {
	var a domain.Article
	var bookmarkTitle, articleTitle string
	var downloaded, triedOut bool
	var added, nextAttempt int64
	err := scan(append([]any{&a.Id, &a.Url, &bookmarkTitle, &articleTitle, &a.Byline, &a.ContentType,
		&a.HasText, &a.HasPdf, &downloaded, &triedOut, &a.Attempts, &nextAttempt, &a.Words, &a.Length, &a.Position, &a.Read, &added}, more...)...)
	a.Added, a.NextAttempt = time.Unix(added, 0), time.Unix(nextAttempt, 0)
	a.Finished, a.Failed = downloaded || triedOut, !downloaded && triedOut
	a.Title = cmp.Or(bookmarkTitle, articleTitle, a.Url)
	return a, err
}

// FindArticles returns the user's read later articles. The unread ones come
// first: those the user started, by when they were last read, and then the
// others, by when they were added. At most maxRead read ones follow.
func (store *Store) FindArticles(userId, maxDownloadAttempts, maxRead int) ([]domain.Article, error) {
	rows, err := store.db.Query(`
		SELECT * FROM (
			SELECT `+articleColumns+`
			FROM read_later rl JOIN bookmarks b ON b.id = rl.bookmark_id
			WHERE rl.user_id = ? AND b.readlater = 1 AND rl.read_at IS NULL
			ORDER BY rl.position > 0 DESC, CASE WHEN rl.position > 0 THEN rl.position_updated ELSE rl.added END DESC, rl.id DESC
		)
		UNION ALL
		SELECT * FROM (
			SELECT `+articleColumns+`
			FROM read_later rl JOIN bookmarks b ON b.id = rl.bookmark_id
			WHERE rl.user_id = ? AND b.readlater = 1 AND rl.read_at IS NOT NULL
			ORDER BY rl.read_at DESC, rl.id DESC
			LIMIT ?
		)`, maxDownloadAttempts, userId, maxDownloadAttempts, userId, maxRead)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var articles []domain.Article
	for rows.Next() {
		article, err := scanArticle(rows.Scan)
		if err != nil {
			return nil, err
		}
		articles = append(articles, article)
	}
	return articles, rows.Err()
}

// GetArticle returns one of the user's articles with its text, or false. The
// bookmark does not have to be marked as read later any more.
func (store *Store) GetArticle(userId int, id int64, maxDownloadAttempts int) (article domain.Article, content string, found bool, err error) {
	row := store.db.QueryRow(`
		SELECT `+articleColumns+`, COALESCE(rl.content, '')
		FROM read_later rl JOIN bookmarks b ON b.id = rl.bookmark_id
		WHERE rl.user_id = ? AND rl.id = ?`, maxDownloadAttempts, userId, id)
	article, err = scanArticle(row.Scan, &content)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Article{}, "", false, nil
	}
	return article, content, err == nil, err
}

// GetArticleImages returns the stored images of an article by their original
// address, without their data.
func (store *Store) GetArticleImages(articleId int64) (map[string]article.Image, error) {
	rows, err := store.db.Query("SELECT id, url, width, height FROM article_images WHERE article_id = ? AND data IS NOT NULL", articleId)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	images := map[string]article.Image{}
	for rows.Next() {
		var id int64
		var address string
		var image article.Image
		if err := rows.Scan(&id, &address, &image.Width, &image.Height); err != nil {
			return nil, err
		}
		image.Path = fmt.Sprintf("/articles/%d/images/%d", articleId, id)
		images[address] = image
	}
	return images, rows.Err()
}

// SetArticleRead marks an article as read or unread. It returns false if the
// user has no such article.
func (store *Store) SetArticleRead(userId int, id int64, read bool) (bool, error) {
	var readAt any
	if read {
		readAt = time.Now().Unix()
	}
	return store.updateArticle("UPDATE read_later SET read_at = ? WHERE user_id = ? AND id = ?", readAt, userId, id)
}

// RetryDownload lets the next run of the crawler download an article, with all
// its attempts, unless it is stored already. It returns false if the user has no
// such article.
func (store *Store) RetryDownload(userId int, id int64) (bool, error) {
	return store.updateArticle(`UPDATE read_later
		SET retrieval_attempt_count = CASE WHEN content IS NULL THEN 0 ELSE retrieval_attempt_count END, next_attempt = 0
		WHERE user_id = ? AND id = ?`, userId, id)
}

// RetryFailedDownloads does this for the user's unread articles that have had
// maxAttempts.
func (store *Store) RetryFailedDownloads(userId, maxAttempts int) error {
	_, err := store.db.Exec(`UPDATE read_later SET retrieval_attempt_count = 0, next_attempt = 0
		WHERE user_id = ? AND content IS NULL AND retrieval_attempt_count >= ? AND read_at IS NULL`, userId, maxAttempts)
	return err
}

// SetArticlePosition saves the place in an article or a PDF. It returns false if the
// user has no such article.
func (store *Store) SetArticlePosition(userId int, id int64, position int) (bool, error) {
	return store.updateArticle("UPDATE read_later SET position = ?, position_updated = ? WHERE user_id = ? AND id = ?",
		position, time.Now().Unix(), userId, id)
}

// SetPdfPages records how many pages a PDF has, which only the browser finds
// out. It returns false if the user has no such PDF.
func (store *Store) SetPdfPages(userId int, id int64, pages int) (bool, error) {
	return store.updateArticle(`UPDATE read_later SET text_length = ?
		WHERE user_id = ? AND id = ? AND EXISTS (SELECT 1 FROM article_pdfs p WHERE p.article_id = read_later.id)`,
		pages*domain.PdfPageLength, userId, id)
}

func (store *Store) updateArticle(query string, args ...any) (bool, error) {
	result, err := store.db.Exec(query, args...)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count > 0, err
}
