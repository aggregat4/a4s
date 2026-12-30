package repository

import "github.com/aggregat4/a4s/pkg/migrations"

var bookmarkMigrations = []migrations.Migration{
	{SequenceId: 1,
		Sql: `
		CREATE TABLE IF NOT EXISTS users (
		id INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT,
		username TEXT NOT NULL,
		password TEXT NOT NULL,
		last_update INTEGER NOT NULL
		);

		CREATE TABLE IF NOT EXISTS bookmarks (
		id INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL,
		url TEXT NOT NULL UNIQUE,
		title TEXT,
		description TEXT,
		tags TEXT,
		private INTEGER NOT NULL,
		created INTEGER NOT NULl,
		updated INTEGER NOT NULL,
		FOREIGN KEY(user_id) REFERENCES users(id)
		);
		
		CREATE INDEX IF NOT EXISTS bookmarks_created_idx ON bookmarks(created);
		`,
	},
	// adding a full text search index to the bookmarks table
	{SequenceId: 2,
		Sql: `
		CREATE VIRTUAL TABLE IF NOT EXISTS bookmarks_fts USING fts5(url, title, description, tags, content='bookmarks', content_rowid='id');
		CREATE TRIGGER IF NOT EXISTS bookmarks_ai AFTER INSERT ON bookmarks BEGIN
			INSERT INTO bookmarks_fts(rowid, url, title, description, tags) VALUES (new.id, new.url, new.title, new.description, new.tags);
		END;
		CREATE TRIGGER IF NOT EXISTS bookmarks_ad AFTER DELETE ON bookmarks BEGIN
			INSERT INTO bookmarks_fts(bookmarks_fts, rowid, url, title, description, tags) VALUES('delete', old.id, old.url, old.title, old.description, old.tags);
		END;
		CREATE TRIGGER IF NOT EXISTS bookmarks_au AFTER UPDATE ON bookmarks BEGIN
			INSERT INTO bookmarks_fts(bookmarks_fts, rowid, url, title, description, tags) VALUES('delete', old.id, old.url, old.title, old.description, old.tags);
			INSERT INTO bookmarks_fts(rowid, url, title, description, tags) VALUES (new.id, new.url, new.title, new.description, new.tags);
		END;
		-- populate the bookmarks_fts table with the existing bookmarks when the bookmarks_fts table is empty
		INSERT INTO bookmarks_fts(bookmarks_fts) VALUES('rebuild');
		`,
	},
	// Adding the ability to mark bookmarks as "read later" and generate an RSS feed on them
	{SequenceId: 3,
		Sql: `
		-- 0 = no read later, 1 = read later
		ALTER TABLE bookmarks ADD COLUMN readlater INTEGER NOT NULL DEFAULT 0;

		-- Should be a UUID for generating a unique feed URL that is unauthenticated but unguessable
		ALTER TABLE users ADD COLUMN feed_id TEXT;

		-- Splitting out the read later bookmark contents into a separate table since it will be
		-- a relatively small subset of all bookmarks and we don't want to bloat the bookmarks table
		-- retrieval_status is 0 for no errors, 1 if an error occurred
		CREATE TABLE IF NOT EXISTS read_later (
		id INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL,
		bookmark_id INTEGER NOT NULL,
		retrieval_attempt_count INTEGER NOT NULL,
		retrieval_status INTEGER NOT NULL,
		retrieval_time INTEGER,
		title TEXT,
		content TEXT,
		FOREIGN KEY(user_id) REFERENCES users(id),
		FOREIGN KEY(bookmark_id) REFERENCES bookmarks(id) ON DELETE CASCADE
		)
		`,
	},
	{SequenceId: 4,
		Sql: `
		-- Adding a column to the read_later table to store the byline of the article
		ALTER TABLE read_later ADD COLUMN byline TEXT;
		ALTER TABLE read_later ADD COLUMN content_type TEXT;
		`,
	},
	// 5 enabled WAL mode, which is now set when the database is opened
	{SequenceId: 6,
		Sql: `
		-- Removing the password column from users as we are switching to using openidconnect for authentication
		ALTER TABLE users DROP COLUMN password;
		`,
	},
	// A URL used to be unique among the bookmarks of all users, so a user who
	// saved one that somebody else had changed that bookmark instead
	{SequenceId: 7,
		Sql: `
		-- SQLite cannot change a constraint, so the table has to be rebuilt. The ids stay
		-- the same because read_later and the search index refer to them.
		CREATE TABLE bookmarks_new (
		id INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL,
		url TEXT NOT NULL,
		title TEXT,
		description TEXT,
		tags TEXT,
		private INTEGER NOT NULL,
		created INTEGER NOT NULL,
		updated INTEGER NOT NULL,
		readlater INTEGER NOT NULL DEFAULT 0,
		UNIQUE(user_id, url),
		FOREIGN KEY(user_id) REFERENCES users(id)
		);
		INSERT INTO bookmarks_new (id, user_id, url, title, description, tags, private, created, updated, readlater)
			SELECT id, user_id, url, title, description, tags, private, created, updated, readlater FROM bookmarks;
		DROP TABLE bookmarks;
		ALTER TABLE bookmarks_new RENAME TO bookmarks;

		-- Dropping the table also dropped its index and the triggers that maintain the search index
		CREATE INDEX bookmarks_created_idx ON bookmarks(created);
		CREATE TRIGGER bookmarks_ai AFTER INSERT ON bookmarks BEGIN
			INSERT INTO bookmarks_fts(rowid, url, title, description, tags) VALUES (new.id, new.url, new.title, new.description, new.tags);
		END;
		CREATE TRIGGER bookmarks_ad AFTER DELETE ON bookmarks BEGIN
			INSERT INTO bookmarks_fts(bookmarks_fts, rowid, url, title, description, tags) VALUES('delete', old.id, old.url, old.title, old.description, old.tags);
		END;
		CREATE TRIGGER bookmarks_au AFTER UPDATE ON bookmarks BEGIN
			INSERT INTO bookmarks_fts(bookmarks_fts, rowid, url, title, description, tags) VALUES('delete', old.id, old.url, old.title, old.description, old.tags);
			INSERT INTO bookmarks_fts(rowid, url, title, description, tags) VALUES (new.id, new.url, new.title, new.description, new.tags);
		END;
		`,
	},
	// Browsers now recognise an unchanged page by its content
	{SequenceId: 8,
		Sql: `
		ALTER TABLE users DROP COLUMN last_update;
		`,
	},
	// The text of an article is now kept, and only the feed has a time limit
	{SequenceId: 9,
		Sql: `
		-- When the bookmark was marked as read later, which can be long after it was created
		ALTER TABLE read_later ADD COLUMN added INTEGER NOT NULL DEFAULT 0;
		UPDATE read_later SET added = (SELECT created FROM bookmarks b WHERE b.id = bookmark_id)
			WHERE EXISTS (SELECT 1 FROM bookmarks b WHERE b.id = bookmark_id);

		DELETE FROM read_later WHERE EXISTS
			(SELECT 1 FROM read_later other WHERE other.bookmark_id = read_later.bookmark_id AND other.id < read_later.id);
		CREATE UNIQUE INDEX read_later_bookmark_idx ON read_later(bookmark_id);

		-- The articles that had expired are downloaded again. They count as added when their
		-- bookmark was created, so the old ones do not come back to the feed.
		INSERT INTO read_later (user_id, bookmark_id, retrieval_attempt_count, retrieval_status, added)
			SELECT user_id, id, 0, 0, created FROM bookmarks b
			WHERE readlater = 1 AND NOT EXISTS (SELECT 1 FROM read_later rl WHERE rl.bookmark_id = b.id);
		`,
	},
	// Articles are shown with copies of their images
	{SequenceId: 10,
		Sql: `
		-- Both are empty until the crawler has examined the text
		ALTER TABLE read_later ADD COLUMN text_length INTEGER;
		ALTER TABLE read_later ADD COLUMN words INTEGER;

		-- data is empty until the image is downloaded, width and height are 0 if unknown
		CREATE TABLE article_images (
		id INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT,
		article_id INTEGER NOT NULL,
		url TEXT NOT NULL,
		attempts INTEGER NOT NULL DEFAULT 0,
		content_type TEXT,
		width INTEGER NOT NULL DEFAULT 0,
		height INTEGER NOT NULL DEFAULT 0,
		data BLOB,
		UNIQUE(article_id, url),
		FOREIGN KEY(article_id) REFERENCES read_later(id) ON DELETE CASCADE
		);
		`,
	},
	// Articles can be read in Bookmarks
	{SequenceId: 11,
		Sql: `
		-- Empty while the article is unread
		ALTER TABLE read_later ADD COLUMN read_at INTEGER;
		-- The place in the text without its markup, in UTF-16 units. 0 is the start.
		ALTER TABLE read_later ADD COLUMN position INTEGER NOT NULL DEFAULT 0;
		ALTER TABLE read_later ADD COLUMN position_updated INTEGER;
		`,
	},
	// Failed downloads are tried again later and later, or when the server asks for it
	{SequenceId: 12,
		Sql: `
		ALTER TABLE read_later ADD COLUMN next_attempt INTEGER NOT NULL DEFAULT 0;
		ALTER TABLE article_images ADD COLUMN next_attempt INTEGER NOT NULL DEFAULT 0;
		`,
	},
	// PDFs can be read in Bookmarks
	{SequenceId: 13,
		Sql: `
		CREATE TABLE article_pdfs (
		article_id INTEGER NOT NULL PRIMARY KEY,
		data BLOB NOT NULL,
		FOREIGN KEY(article_id) REFERENCES read_later(id) ON DELETE CASCADE
		);

		-- Only their type was stored, so they are downloaded again. Other files can turn out to
		-- be PDFs too.
		UPDATE read_later SET content = NULL, text_length = NULL, words = NULL, retrieval_attempt_count = 0, next_attempt = 0
			WHERE content = '' AND (content_type LIKE 'application/pdf%' OR content_type LIKE 'application/x-pdf%'
				OR content_type LIKE 'application/octet-stream%' OR content_type LIKE 'binary/octet-stream%');
		`,
	},
}
