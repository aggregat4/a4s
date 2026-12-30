package repository

import (
	"database/sql"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/aggregat4/a4s/apps/bookmarks/internal/domain"
	"github.com/aggregat4/a4s/pkg/migrations"
	"github.com/aggregat4/a4s/pkg/sqlite"
	"github.com/google/uuid"
)

type Store struct {
	db *sql.DB
}

func (store *Store) Close() {
	store.db.Close()
}

func (store *Store) InitAndVerifyDb(filename string) error {
	var err error
	store.db, err = sqlite.Open(filename)
	if err != nil {
		return err
	}
	return migrations.MigrateSchema(store.db, bookmarkMigrations)
}

func (store *Store) FindOrCreateUser(initdbUsername string) (int, error) {
	rows, err := store.db.Query("SELECT id FROM users WHERE username = ?", initdbUsername)
	if err != nil {
		return -1, err
	}
	defer rows.Close()

	if !rows.Next() {
		feedId := uuid.New().String()
		result, err := store.db.Exec("INSERT INTO users (username, feed_id) VALUES (?, ?)", initdbUsername, feedId)
		if err != nil {
			return -1, err
		}
		lastInsertId, err := result.LastInsertId()
		if err != nil {
			return -1, err
		}
		return int(lastInsertId), nil
	} else {
		var userid int
		err = rows.Scan(&userid)
		if err != nil {
			return -1, err
		}
		return userid, nil
	}
}

// GetBookmarks returns a page of a user's bookmarks, and one more if there are
// further ones. A search can use SQLite's full-text query syntax. Text that is
// not valid syntax, such as c++ or example.com, finds the bookmarks that contain
// all of its words.
func (store *Store) GetBookmarks(searchQuery string, direction int, userid int, offset int64, pageSize int) ([]domain.Bookmark, error) {
	bookmarks, err := store.findBookmarks(searchQuery, direction, userid, offset, pageSize)
	if err != nil && searchQuery != "" {
		return store.findBookmarks(literalQuery(searchQuery), direction, userid, offset, pageSize)
	}
	return bookmarks, err
}

// literalQuery quotes each word, so that none of it is read as query syntax.
func literalQuery(text string) string {
	words := strings.Fields(strings.ReplaceAll(text, "\x00", " "))
	for i, word := range words {
		words[i] = `"` + strings.ReplaceAll(word, `"`, `""`) + `"`
	}
	return strings.Join(words, " ")
}

func (store *Store) findBookmarks(searchQuery string, direction int, userid int, offset int64, pageSize int) ([]domain.Bookmark, error) {
	bookmarks := make([]domain.Bookmark, 0)
	// This is efficient paging as per https://www2.sqlite.org/cvstrac/wiki?p=ScrollingCursor
	// we use an anchor value and reverse the sorting based on what direction we are paging
	// The baseline is a list of bookmarks in descending order of creation date and moving
	// left means seeing newer bookmarks, and moving right means seeing older bookmarks
	var sqlQuery string
	var rows *sql.Rows
	var err error
	// we are querying for one element more so that we can determine whether we have reached the end of the dataset or not
	// this then allows us to disable paging in a certain direction
	if searchQuery != "" {
		if direction == domain.DirectionRight {
			sqlQuery = `
				SELECT b.url, highlight(bookmarks_fts, 1, '{{mark}}', '{{endmark}}'), highlight(bookmarks_fts, 2, '{{mark}}', '{{endmark}}'), highlight(bookmarks_fts, 3, '{{mark}}', '{{endmark}}'), b.private, b.readlater, b.created, b.updated, (SELECT rl.id FROM read_later rl WHERE rl.bookmark_id = b.id AND (rl.content <> '' OR EXISTS (SELECT 1 FROM article_pdfs p WHERE p.article_id = rl.id)))
				FROM bookmarks_fts bfts, bookmarks b
				WHERE bfts.rowid = b.id
				AND b.user_id = ?
				AND b.created < ?
				AND bookmarks_fts MATCH ?
				ORDER BY b.created DESC
				LIMIT ?`
		} else {
			sqlQuery = `
				SELECT b.url, highlight(bookmarks_fts, 1, '{{mark}}', '{{endmark}}'), highlight(bookmarks_fts, 2, '{{mark}}', '{{endmark}}'), highlight(bookmarks_fts, 3, '{{mark}}', '{{endmark}}'), b.private, b.readlater, b.created, b.updated, (SELECT rl.id FROM read_later rl WHERE rl.bookmark_id = b.id AND (rl.content <> '' OR EXISTS (SELECT 1 FROM article_pdfs p WHERE p.article_id = rl.id)))
				FROM bookmarks_fts bfts, bookmarks b
				WHERE bfts.rowid = b.id
				AND b.user_id = ?
				AND b.created > ?
				AND bookmarks_fts MATCH ?
				ORDER BY b.created ASC
				LIMIT ?`
		}
		rows, err = store.db.Query(sqlQuery, userid, offset, searchQuery, pageSize+1)
	} else {
		if direction == domain.DirectionRight {
			sqlQuery = "SELECT url, title, description, tags, private, readlater, created, updated, (SELECT rl.id FROM read_later rl WHERE rl.bookmark_id = b.id AND (rl.content <> '' OR EXISTS (SELECT 1 FROM article_pdfs p WHERE p.article_id = rl.id))) FROM bookmarks b WHERE user_id = ? AND created < ? ORDER BY created DESC LIMIT ?"
		} else {
			sqlQuery = "SELECT url, title, description, tags, private, readlater, created, updated, (SELECT rl.id FROM read_later rl WHERE rl.bookmark_id = b.id AND (rl.content <> '' OR EXISTS (SELECT 1 FROM article_pdfs p WHERE p.article_id = rl.id))) FROM bookmarks b WHERE user_id = ? AND created > ? ORDER BY created ASC LIMIT ?"
		}
		rows, err = store.db.Query(sqlQuery, userid, offset, pageSize+1)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var url, title, description, tags sql.NullString
		var createdInt, updatedInt, private, readlater int64
		var articleId sql.NullInt64
		err = rows.Scan(&url, &title, &description, &tags, &private, &readlater, &createdInt, &updatedInt, &articleId)
		if err != nil {
			return nil, err
		}
		bookmarks = append(bookmarks, domain.Bookmark{URL: url.String, Title: title.String, Description: description.String, Tags: tags.String, Private: private == 1, Readlater: readlater == 1, Created: time.Unix(createdInt, 0), Updated: time.Unix(updatedInt, 0), ArticleId: articleId.Int64})
	}
	return bookmarks, rows.Err()
}

func (store *Store) GetOrCreateFeedIdForUser(userid int) (string, error) {
	feedId, err := store.getFeedIdForUser(userid)
	if err != nil {
		if err != sql.ErrNoRows {
			return "", err
		}
		feedId = uuid.New().String()
		_, err = store.db.Exec("UPDATE users SET feed_id = ? WHERE id = ?", feedId, userid)
		if err != nil {
			return "", err
		}
	}
	return feedId, nil
}

func (store *Store) getFeedIdForUser(userid int) (string, error) {
	var feedId sql.NullString
	err := store.db.QueryRow("SELECT feed_id FROM users WHERE id = ?", userid).Scan(&feedId)
	if err != nil {
		return "", err
	}
	if feedId.Valid {
		return feedId.String, nil
	}
	return "", sql.ErrNoRows
}

func (store *Store) FindExistingBookmark(url string, userid int) (domain.Bookmark, error) {
	handleError := func(err error) error {
		log.Println(err)
		return err
	}
	rows, err := store.db.Query("SELECT url, title, description, tags, private, readlater, created, updated FROM bookmarks WHERE user_id = ? AND url = ?",
		userid, url)
	if err != nil {
		return domain.Bookmark{}, handleError(err)
	}
	defer rows.Close()
	if rows.Next() {
		var dbUrl, dbTitle, dbDescription, dbTags string
		var dbCreated, dbUpdated, dbPrivate, dbReadlater uint64
		err = rows.Scan(&dbUrl, &dbTitle, &dbDescription, &dbTags, &dbPrivate, &dbReadlater, &dbCreated, &dbUpdated)
		if err != nil {
			return domain.Bookmark{}, handleError(err)
		}
		return domain.Bookmark{URL: dbUrl, Title: dbTitle, Description: dbDescription, Tags: dbTags, Private: dbPrivate == 1, Readlater: dbReadlater == 1, Created: time.Unix(int64(dbCreated), 0), Updated: time.Unix(int64(dbUpdated), 0)}, nil
	}
	return domain.Bookmark{}, nil
}

func (store *Store) FindExistingBookmarkId(url string, userid int) (int64, error) {
	rows, err := store.db.Query("SELECT id FROM bookmarks WHERE user_id = ? AND url = ?", userid, url)
	if err != nil {
		return -1, err
	}
	defer rows.Close()
	if rows.Next() {
		var id int64
		err = rows.Scan(&id)
		if err != nil {
			return -1, err
		}
		return id, nil
	}
	return -1, errors.New("bookmark not found")
}

func (store *Store) DeleteBookmark(url string, userid int) error {
	_, err := store.db.Exec("DELETE FROM bookmarks WHERE user_id = ? AND url = ?", userid, url)
	return err
}

// AddOrUpdateBookmark saves a bookmark. The user may have saved the URL before:
// that bookmark then gets the new contents. Marking it as read later again makes
// its article unread, and allows new attempts if the download failed.
func (store *Store) AddOrUpdateBookmark(bookmark domain.Bookmark, userid int) error {
	tx, err := store.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	if bookmark.Readlater {
		_, err = tx.Exec(`
			UPDATE read_later
			SET added = ?, read_at = NULL, next_attempt = 0, retrieval_attempt_count = CASE WHEN content IS NULL THEN 0 ELSE retrieval_attempt_count END
			WHERE bookmark_id IN (SELECT id FROM bookmarks WHERE user_id = ? AND url = ? AND readlater = 0)`,
			now, userid, bookmark.URL)
		if err != nil {
			return err
		}
	}
	_, err = tx.Exec(`
			INSERT INTO bookmarks (user_id, url, title, description, tags, private, readlater, created, updated) 
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(user_id, url) DO UPDATE SET title = ?, description = ?, tags = ?, private = ?, readlater = ?, updated = ?`,
		userid, bookmark.URL, bookmark.Title, bookmark.Description, bookmark.Tags, bookmark.Private, bookmark.Readlater, now, now,
		bookmark.Title, bookmark.Description, bookmark.Tags, bookmark.Private, bookmark.Readlater, now)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (store *Store) FindUserIdForFeedId(feedId string) (string, error) {
	rows, err := store.db.Query("SELECT id FROM users WHERE feed_id = ?", feedId)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	if rows.Next() {
		var userId string
		err = rows.Scan(&userId)
		if err != nil {
			return "", err
		}
		return userId, nil
	}
	return "", errors.New("feed not found")
}

// FindReadLaterBookmarksWithContent returns the unread bookmarks that a user
// marked as read later after the cutoff time and that are downloaded, and those where
// maxDownloadAttempts downloads failed. It leaves out those still waiting for a
// download.
func (store *Store) FindReadLaterBookmarksWithContent(userId string, maxDownloadAttempts int, cutoff int64) ([]domain.ReadLaterBookmarkWithContent, error) {
	rows, err := store.db.Query(
		`
		SELECT b.url, rl.retrieval_status, rl.retrieval_time, rl.title, rl.byline, rl.content, rl.content_type
		FROM read_later rl, bookmarks b
		WHERE rl.user_id = ?
		AND rl.bookmark_id = b.id
		AND b.readlater = 1
		AND rl.read_at IS NULL
		AND rl.added > ?
		AND (rl.content IS NOT NULL OR rl.retrieval_attempt_count >= ?)
		`, userId, cutoff, maxDownloadAttempts)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []domain.ReadLaterBookmarkWithContent
	for rows.Next() {
		var url string
		var retrievalStatus int
		var retrievalTimeOrNull sql.NullInt64
		var title, byline, content, contentType sql.NullString
		err = rows.Scan(&url, &retrievalStatus, &retrievalTimeOrNull, &title, &byline, &content, &contentType)
		// fmt.Println(url, retrievalStatus, retrievalTimeOrNull, title, byline)
		if err != nil {
			return nil, err
		}
		var retrievalTime int64
		retrievalTime = 0
		if retrievalTimeOrNull.Valid {
			retrievalTime = retrievalTimeOrNull.Int64
		}
		result = append(result, domain.ReadLaterBookmarkWithContent{
			Url:                   url,
			SuccessfullyRetrieved: retrievalStatus == 0,
			Title:                 title.String,
			Content:               content.String,
			Byline:                byline.String,
			RetrievalTime:         time.Unix(retrievalTime, 0),
			ContentType:           contentType.String,
		})
	}
	return result, nil
}

// GetBookmarksToDownload queries the database to find bookmarks that have been
// marked for downloading content but have not succeeded yet, limiting results
// to those that have had less than maxDownloadAttempts and whose next attempt is due. It returns a slice of
// ReadLaterBookmark structs containing the id, url, and current attempt count
// for each matching bookmark.
func (store *Store) GetBookmarksToDownload(maxDownloadAttempts, maxBookmarksToDownload int) ([]domain.ReadLaterBookmark, error) {
	rows, err := store.db.Query(
		`
        SELECT rl.id, b.url, rl.retrieval_attempt_count
        FROM bookmarks b, read_later rl
        WHERE b.id = rl.bookmark_id
		AND b.readlater = 1
		AND rl.content is NULL
        AND rl.retrieval_attempt_count < ?
		AND rl.next_attempt <= ?
		ORDER BY rl.added DESC
		LIMIT ?
        `,
		maxDownloadAttempts, time.Now().Unix(), maxBookmarksToDownload,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	bookmarksToDownload := make([]domain.ReadLaterBookmark, 0)
	for rows.Next() {
		var readLaterId uint64
		var attemptCount int
		var url string
		err := rows.Scan(&readLaterId, &url, &attemptCount)
		if err != nil {
			return nil, err
		}
		bookmarksToDownload = append(bookmarksToDownload, domain.ReadLaterBookmark{
			Id:           readLaterId,
			Url:          url,
			AttemptCount: attemptCount,
		})
	}
	return bookmarksToDownload, nil
}

// MarkBookmarkAsFailedToDownload records how many attempts there were, and that
// the next one has to wait.
func (store *Store) MarkBookmarkAsFailedToDownload(bookmarkId uint64, attempts int, next time.Time) error {
	_, err := store.db.Exec(
		`
		UPDATE read_later
		SET retrieval_status = 1, retrieval_attempt_count = ?, next_attempt = ?
		WHERE id = ?
		`,
		attempts, next.Unix(), bookmarkId,
	)
	return err
}

// SaveBookmarkContent updates the read_later table with the content, metadata,
// and download status for the given bookmark ID. It sets the retrieval_status
// to 0 to indicate successful download and increments the attempt count.
func (store *Store) SaveBookmarkContent(bookmarkId uint64, downloadedUrl domain.ReadLaterBookmarkWithContent, content string, attempts int) error {
	tx, err := store.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(
		`
		UPDATE read_later
		SET retrieval_status = 0, retrieval_time = ?, title = ?, byline = ?, content = ?, retrieval_attempt_count = ?, content_type = ?
		WHERE id = ?
		`,
		downloadedUrl.RetrievalTime.Unix(), downloadedUrl.Title, downloadedUrl.Byline, content, attempts, downloadedUrl.ContentType, bookmarkId,
	)
	if err != nil {
		return err
	}
	if downloadedUrl.Pdf != nil {
		// The bookmark may have been deleted in the meantime.
		if _, err := tx.Exec("INSERT INTO article_pdfs (article_id, data) SELECT id, ? FROM read_later WHERE id = ?", downloadedUrl.Pdf, bookmarkId); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Identifying new feed candidates means finding bookmarks marked with `readlater`
// that have not been added to the read_later table yet and adding them.
func (store *Store) FindFeedCandidates() ([]domain.FeedCandidate, error) {
	rows, err := store.db.Query(
		`
		SELECT b.id, b.user_id
		FROM bookmarks b LEFT JOIN read_later rl ON b.id = rl.bookmark_id
		WHERE b.readlater = 1
		AND rl.id IS NULL
		`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	feedCandidates := make([]domain.FeedCandidate, 0)
	for rows.Next() {
		var bookmarkId, userId int
		err = rows.Scan(&bookmarkId, &userId)
		if err != nil {
			return nil, err
		}
		log.Printf("Adding new candidate with id %d", bookmarkId)
		feedCandidates = append(feedCandidates, domain.FeedCandidate{BookmarkId: bookmarkId, UserId: userId})
	}
	return feedCandidates, nil
}

func (store *Store) SaveFeedCandidate(feedCandidate domain.FeedCandidate) error {
	_, err := store.db.Exec(
		`INSERT INTO read_later (user_id, bookmark_id, retrieval_attempt_count, retrieval_status, added) VALUES (?, ?, ?, ?, ?)`,
		feedCandidate.UserId, feedCandidate.BookmarkId, 0, 0, time.Now().Unix())
	return err
}

func (store *Store) SaveBookmarks(userId int, bookmarks []domain.Bookmark) error {
	stmt, err := store.db.Prepare("INSERT INTO bookmarks (user_id, url, title, description, tags, private, created, updated) VALUES (?, ?, ?, ?, ?, ?, ?, ?)")
	if err != nil {
		return err
	}
	defer stmt.Close()
	count := 0
	for _, b := range bookmarks {
		private := 0
		if b.Private {
			private = 1
		}
		_, err = stmt.Exec(userId, b.URL, b.Title, b.Description, b.Tags, private, b.Created.Unix(), b.Updated.Unix())
		if err != nil {
			return err
		}
		count = count + 1
		if count%25 == 0 {
			log.Println("Imported", count, "bookmarks")
		}
	}
	return nil
}
