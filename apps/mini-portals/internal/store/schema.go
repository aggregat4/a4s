package store

import "github.com/aggregat4/a4s/pkg/migrations"

// Times are Unix seconds in UTC.
var schema = []migrations.Migration{
	{SequenceId: 1, Sql: `
		-- A work in the catalog. The id is its stable address; the slug only
		-- makes the address readable and may change.
		CREATE TABLE entries (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			slug TEXT NOT NULL,
			title TEXT NOT NULL,
			type TEXT NOT NULL DEFAULT '',
			year INTEGER,
			post TEXT NOT NULL DEFAULT '',
			created INTEGER NOT NULL,
			updated INTEGER NOT NULL
		);

		-- Something published on an entry. Only links for now.
		CREATE TABLE resources (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			entry_id INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
			kind TEXT NOT NULL CHECK (kind IN ('link')),
			url TEXT NOT NULL,
			title TEXT NOT NULL DEFAULT '',
			annotation TEXT NOT NULL DEFAULT '',
			position INTEGER NOT NULL,
			created INTEGER NOT NULL,
			updated INTEGER NOT NULL
		);
		CREATE INDEX resources_entry_idx ON resources(entry_id, position);

		-- A suggested change waiting for review. made_by says how it was
		-- made: "curator" for one added by hand, later a model and prompt
		-- version.
		CREATE TABLE proposals (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			kind TEXT NOT NULL CHECK (kind IN ('add_link')),
			state TEXT NOT NULL CHECK (state IN ('pending', 'approved', 'rejected')),
			entry_id INTEGER REFERENCES entries(id) ON DELETE SET NULL,
			url TEXT NOT NULL,
			title TEXT NOT NULL DEFAULT '',
			annotation TEXT NOT NULL DEFAULT '',
			source_url TEXT NOT NULL,
			excerpt TEXT NOT NULL DEFAULT '',
			made_by TEXT NOT NULL,
			created INTEGER NOT NULL,
			reviewed INTEGER,
			resource_id INTEGER REFERENCES resources(id) ON DELETE SET NULL
		);
		CREATE INDEX proposals_state_idx ON proposals(state, created);

		-- Every source a curator has reviewed, so that it is not proposed
		-- again.
		CREATE TABLE sources (
			url TEXT PRIMARY KEY,
			reviewed INTEGER NOT NULL
		);

		-- What was published, for /recent and the feed. Titles and URLs are
		-- copied, so the record stays when a resource is removed.
		CREATE TABLE changes (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			at INTEGER NOT NULL,
			kind TEXT NOT NULL CHECK (kind IN ('entry_added', 'link_added')),
			entry_id INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
			title TEXT NOT NULL,
			url TEXT NOT NULL DEFAULT '',
			annotation TEXT NOT NULL DEFAULT ''
		);
		CREATE INDEX changes_at_idx ON changes(at);
	`},
}
