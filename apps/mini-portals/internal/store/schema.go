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
	{SequenceId: 2, Sql: `
		-- A URL a curator submitted, waiting to be read and drafted into a
		-- proposal.
		CREATE TABLE submissions (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			url TEXT NOT NULL,
			state TEXT NOT NULL CHECK (state IN ('queued', 'working', 'done', 'failed')),
			error TEXT NOT NULL DEFAULT '',
			proposal_id INTEGER REFERENCES proposals(id) ON DELETE SET NULL,
			created INTEGER NOT NULL,
			updated INTEGER NOT NULL
		);
		CREATE INDEX submissions_state_idx ON submissions(state, created);

		-- A page as it was read, kept so that a draft can be made again
		-- from the same input.
		CREATE TABLE snapshots (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			url TEXT NOT NULL,
			final_url TEXT NOT NULL,
			fetched INTEGER NOT NULL,
			content_type TEXT NOT NULL,
			title TEXT NOT NULL,
			text TEXT NOT NULL,
			sha256 TEXT NOT NULL
		);

		-- How a proposal was made.
		ALTER TABLE proposals ADD COLUMN snapshot_id INTEGER REFERENCES snapshots(id) ON DELETE SET NULL;
		ALTER TABLE proposals ADD COLUMN model TEXT NOT NULL DEFAULT '';
		ALTER TABLE proposals ADD COLUMN prompt_version TEXT NOT NULL DEFAULT '';
		ALTER TABLE proposals ADD COLUMN confidence TEXT NOT NULL DEFAULT '';
		ALTER TABLE proposals ADD COLUMN reason TEXT NOT NULL DEFAULT '';

		-- Paid calls. A call reserves its most possible cost before it is
		-- made, and records what it cost afterwards. Amounts are millionths
		-- of the budget's currency.
		CREATE TABLE spending (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			at INTEGER NOT NULL,
			month TEXT NOT NULL,
			purpose TEXT NOT NULL,
			state TEXT NOT NULL CHECK (state IN ('reserved', 'settled')),
			reserved INTEGER NOT NULL,
			cost INTEGER,
			detail TEXT NOT NULL DEFAULT ''
		);
		CREATE INDEX spending_month_idx ON spending(month);
	`},
	{SequenceId: 3, Sql: `
		-- The Wikidata item an entry describes, such as Q1655766.
		ALTER TABLE entries ADD COLUMN wikidata TEXT;
		CREATE UNIQUE INDEX entries_wikidata_idx ON entries(wikidata) WHERE wikidata IS NOT NULL;

		-- Other names of an entry, in any language, to match sources by.
		CREATE TABLE entry_aliases (
			entry_id INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
			name TEXT NOT NULL,
			position INTEGER NOT NULL,
			PRIMARY KEY (entry_id, name)
		);

		-- A suggested new entry: from seeding, or drafted from a source that
		-- no entry fits, which then becomes the entry's first link.
		CREATE TABLE entry_proposals (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			state TEXT NOT NULL CHECK (state IN ('pending', 'approved', 'rejected')),
			made_by TEXT NOT NULL,
			title TEXT NOT NULL,
			type TEXT NOT NULL DEFAULT '',
			year INTEGER,
			aliases TEXT NOT NULL DEFAULT '',
			wikidata TEXT,
			url TEXT NOT NULL DEFAULT '',
			link_title TEXT NOT NULL DEFAULT '',
			annotation TEXT NOT NULL DEFAULT '',
			source_url TEXT NOT NULL DEFAULT '',
			excerpt TEXT NOT NULL DEFAULT '',
			snapshot_id INTEGER REFERENCES snapshots(id) ON DELETE SET NULL,
			model TEXT NOT NULL DEFAULT '',
			prompt_version TEXT NOT NULL DEFAULT '',
			confidence TEXT NOT NULL DEFAULT '',
			reason TEXT NOT NULL DEFAULT '',
			entry_id INTEGER REFERENCES entries(id) ON DELETE SET NULL,
			created INTEGER NOT NULL,
			reviewed INTEGER
		);
		CREATE UNIQUE INDEX entry_proposals_wikidata_idx ON entry_proposals(wikidata) WHERE wikidata IS NOT NULL;
		CREATE INDEX entry_proposals_state_idx ON entry_proposals(state, created);

		-- A request to seed the catalog, worked in the background.
		CREATE TABLE seed_runs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			state TEXT NOT NULL CHECK (state IN ('queued', 'working', 'done', 'failed')),
			proposed INTEGER NOT NULL DEFAULT 0,
			error TEXT NOT NULL DEFAULT '',
			created INTEGER NOT NULL,
			updated INTEGER NOT NULL
		);
	`},
	{SequenceId: 4, Sql: `
		-- A picture of an entry. A proposed one waits for review; an
		-- approved one belongs to the entry. Only published ones are shown
		-- to the public: those whose licence lets the portal show them, and
		-- those a curator published explicitly. The bytes are the image
		-- encoded afresh, in full and in a small size for galleries.
		CREATE TABLE images (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			entry_id INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
			state TEXT NOT NULL CHECK (state IN ('proposed', 'approved')),
			position INTEGER NOT NULL DEFAULT 0,
			alt TEXT NOT NULL DEFAULT '',
			credit TEXT NOT NULL DEFAULT '',
			licence TEXT NOT NULL CHECK (licence IN ('open', 'permission', 'unknown', 'restricted')),
			licence_name TEXT NOT NULL DEFAULT '',
			licence_url TEXT NOT NULL DEFAULT '',
			source_url TEXT NOT NULL DEFAULT '',
			file_url TEXT NOT NULL DEFAULT '',
			published INTEGER NOT NULL DEFAULT 0,
			made_by TEXT NOT NULL,
			sha256 TEXT NOT NULL,
			media_type TEXT NOT NULL,
			width INTEGER NOT NULL,
			height INTEGER NOT NULL,
			small_media_type TEXT NOT NULL,
			small_width INTEGER NOT NULL,
			small_height INTEGER NOT NULL,
			created INTEGER NOT NULL,
			updated INTEGER NOT NULL,
			data BLOB NOT NULL,
			small_data BLOB NOT NULL
		);
		CREATE UNIQUE INDEX images_entry_sha_idx ON images(entry_id, sha256);
		CREATE INDEX images_entry_idx ON images(entry_id, state, position);
		CREATE INDEX images_state_idx ON images(state, created);

		-- A request to look for images at an address, for one entry,
		-- worked in the background.
		CREATE TABLE image_imports (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			entry_id INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
			url TEXT NOT NULL,
			state TEXT NOT NULL CHECK (state IN ('queued', 'working', 'done', 'failed')),
			proposed INTEGER NOT NULL DEFAULT 0,
			error TEXT NOT NULL DEFAULT '',
			created INTEGER NOT NULL,
			updated INTEGER NOT NULL
		);
		CREATE INDEX image_imports_state_idx ON image_imports(state, id);

		-- Image files a curator rejected or removed, so that they are not
		-- proposed again.
		CREATE TABLE rejected_image_files (
			url TEXT PRIMARY KEY,
			rejected INTEGER NOT NULL
		);

		-- Seeded works may name their picture on Wikimedia Commons.
		ALTER TABLE entry_proposals ADD COLUMN image_url TEXT NOT NULL DEFAULT '';

		-- Published images are changes too. SQLite cannot change a CHECK
		-- constraint, so the table is made anew.
		CREATE TABLE changes_new (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			at INTEGER NOT NULL,
			kind TEXT NOT NULL CHECK (kind IN ('entry_added', 'link_added', 'image_published')),
			entry_id INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
			title TEXT NOT NULL,
			url TEXT NOT NULL DEFAULT '',
			annotation TEXT NOT NULL DEFAULT '',
			image_id INTEGER REFERENCES images(id) ON DELETE CASCADE
		);
		INSERT INTO changes_new (id, at, kind, entry_id, title, url, annotation)
			SELECT id, at, kind, entry_id, title, url, annotation FROM changes;
		DROP TABLE changes;
		ALTER TABLE changes_new RENAME TO changes;
		CREATE INDEX changes_at_idx ON changes(at);
		CREATE UNIQUE INDEX changes_image_idx ON changes(image_id) WHERE image_id IS NOT NULL;
	`},
	{SequenceId: 5, Sql: `
		-- A search for pages: monitoring, which runs on a schedule, or
		-- "Find sources" for one entry. Pages it finds wait as submissions.
		CREATE TABLE search_runs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			kind TEXT NOT NULL CHECK (kind IN ('monitor', 'find')),
			entry_id INTEGER REFERENCES entries(id) ON DELETE CASCADE,
			state TEXT NOT NULL CHECK (state IN ('queued', 'working', 'done', 'failed')),
			searches INTEGER NOT NULL DEFAULT 0,
			found INTEGER NOT NULL DEFAULT 0,
			queued INTEGER NOT NULL DEFAULT 0,
			dropped INTEGER NOT NULL DEFAULT 0,
			error TEXT NOT NULL DEFAULT '',
			created INTEGER NOT NULL,
			updated INTEGER NOT NULL
		);
		CREATE INDEX search_runs_kind_idx ON search_runs(kind, entry_id, id);

		-- found_by says how the portal found a page, such as a search for
		-- "Tadao Ando"; it is empty for a page a curator submitted.
		ALTER TABLE submissions ADD COLUMN found_by TEXT NOT NULL DEFAULT '';
		ALTER TABLE submissions ADD COLUMN run_id INTEGER REFERENCES search_runs(id) ON DELETE SET NULL;
		ALTER TABLE proposals ADD COLUMN found_by TEXT NOT NULL DEFAULT '';
		ALTER TABLE entry_proposals ADD COLUMN found_by TEXT NOT NULL DEFAULT '';
	`},
	{SequenceId: 6, Sql: `
		-- Found pages that searches leave out: those drafting judged to be
		-- about no work, and those a curator dismissed after they could not
		-- be read. A curator may still submit them.
		CREATE TABLE skipped_pages (
			url TEXT PRIMARY KEY,
			skipped INTEGER NOT NULL
		);
	`},
	{SequenceId: 7, Sql: `
		-- A thumbnail of each image for lists such as the public index. Its
		-- shorter side is at most 160 pixels. Images stored before have
		-- none: they are not shown in lists until they are uploaded again.
		ALTER TABLE images ADD COLUMN thumb_media_type TEXT NOT NULL DEFAULT '';
		ALTER TABLE images ADD COLUMN thumb_width INTEGER NOT NULL DEFAULT 0;
		ALTER TABLE images ADD COLUMN thumb_height INTEGER NOT NULL DEFAULT 0;
		ALTER TABLE images ADD COLUMN thumb_data BLOB NOT NULL DEFAULT x'';
	`},
	{SequenceId: 8, Sql: `
		-- How many works a seed run found in Wikidata, new or known.
		ALTER TABLE seed_runs ADD COLUMN found INTEGER NOT NULL DEFAULT 0;
	`},
	{SequenceId: 9, Sql: `
		-- A discarded entry is hidden from the public site with its links
		-- and images, and kept so that nothing proposes it again. discarded
		-- is when, and NULL for an entry in the catalog.
		ALTER TABLE entries ADD COLUMN discarded INTEGER;
		ALTER TABLE entries ADD COLUMN discard_reason TEXT NOT NULL DEFAULT '';
	`},
	{SequenceId: 10, Sql: `
		-- What the last check of a link found. check_state is '' before the
		-- first check, then 'ok', 'failing' (failed once, checked again a
		-- day later), 'dead' (failed twice in a row), 'refused' (the site
		-- would not answer a robot) or 'unchecked' (robots.txt keeps robots
		-- out). archive_url is an archived copy, looked for when it died.
		ALTER TABLE resources ADD COLUMN checked INTEGER;
		ALTER TABLE resources ADD COLUMN check_state TEXT NOT NULL DEFAULT '';
		ALTER TABLE resources ADD COLUMN check_note TEXT NOT NULL DEFAULT '';
		ALTER TABLE resources ADD COLUMN failures INTEGER NOT NULL DEFAULT 0;
		ALTER TABLE resources ADD COLUMN dead_since INTEGER;
		ALTER TABLE resources ADD COLUMN archive_url TEXT NOT NULL DEFAULT '';
		CREATE INDEX resources_checked_idx ON resources(checked);
	`},
	{SequenceId: 11, Sql: `
		-- A discarded entry that was merged into another, whose address
		-- leads there now.
		ALTER TABLE entries ADD COLUMN merged_into INTEGER REFERENCES entries(id);

		-- Pairs of entries a curator found are not the same work, though
		-- they share a name; a is the smaller id.
		CREATE TABLE distinct_entries (
			a INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
			b INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
			PRIMARY KEY (a, b),
			CHECK (a < b)
		);
	`},
	{SequenceId: 12, Sql: `
		-- A link proposal for a work that is itself waiting as a proposed
		-- entry; approving that entry gives the link its entry.
		ALTER TABLE proposals ADD COLUMN entry_proposal_id INTEGER REFERENCES entry_proposals(id) ON DELETE SET NULL;
	`},
	{SequenceId: 13, Sql: `
		-- When a curator confirmed an entry is right; NULL while it is not.
		ALTER TABLE entries ADD COLUMN verified INTEGER;
	`},
	{SequenceId: 14, Sql: `
		-- Research on an entry: a model's précis of what its pages say,
		-- kept with the pages it was written from. corrections is JSON:
		-- the changes to the entry's fields the pages suggest.
		CREATE TABLE research (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			entry_id INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
			state TEXT NOT NULL CHECK (state IN ('queued', 'working', 'done', 'failed')),
			error TEXT NOT NULL DEFAULT '',
			precis TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT '',
			corrections TEXT NOT NULL DEFAULT '[]',
			model TEXT NOT NULL DEFAULT '',
			prompt_version TEXT NOT NULL DEFAULT '',
			applied INTEGER,
			created INTEGER NOT NULL,
			updated INTEGER NOT NULL
		);
		CREATE INDEX research_entry_idx ON research(entry_id, id);

		-- The pages a précis was written from, numbered as it cites them.
		-- changed says the page differs from when its link was drafted.
		CREATE TABLE research_sources (
			research_id INTEGER NOT NULL REFERENCES research(id) ON DELETE CASCADE,
			position INTEGER NOT NULL,
			snapshot_id INTEGER NOT NULL REFERENCES snapshots(id),
			changed INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (research_id, position)
		);
	`},
	{SequenceId: 15, Sql: `
		-- A model's draft of an entry's post, proposed against the post
		-- it had then (base_post): approving it replaces the post, unless
		-- the post changed since. instruction is what the curator asked
		-- for, such as "shorter"; research_id the précis it drew on.
		CREATE TABLE post_drafts (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			entry_id INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
			state TEXT NOT NULL CHECK (state IN ('queued', 'working', 'ready', 'failed', 'approved', 'rejected')),
			instruction TEXT NOT NULL DEFAULT '',
			research_id INTEGER REFERENCES research(id) ON DELETE SET NULL,
			base_post TEXT NOT NULL DEFAULT '',
			post TEXT NOT NULL DEFAULT '',
			model TEXT NOT NULL DEFAULT '',
			prompt_version TEXT NOT NULL DEFAULT '',
			error TEXT NOT NULL DEFAULT '',
			created INTEGER NOT NULL,
			updated INTEGER NOT NULL
		);
		CREATE INDEX post_drafts_entry_idx ON post_drafts(entry_id, id);
	`},
	{SequenceId: 16, Sql: `
		-- The pages behind what the portal wrote about a link: the page
		-- its annotation was drafted from, the page the entry's post was
		-- drafted from, and the page as the portal last read it, checking
		-- the link or researching. A page read since that differs from
		-- the one drafted from has changed.
		ALTER TABLE resources ADD COLUMN annotation_snapshot_id INTEGER REFERENCES snapshots(id) ON DELETE SET NULL;
		ALTER TABLE resources ADD COLUMN post_snapshot_id INTEGER REFERENCES snapshots(id) ON DELETE SET NULL;
		ALTER TABLE resources ADD COLUMN read_snapshot_id INTEGER REFERENCES snapshots(id) ON DELETE SET NULL;
		UPDATE resources SET annotation_snapshot_id = COALESCE(
			(SELECT MAX(p.snapshot_id) FROM proposals p WHERE p.resource_id = resources.id),
			(SELECT MAX(ep.snapshot_id) FROM entry_proposals ep
			 WHERE ep.entry_id = resources.entry_id AND ep.url = resources.url AND ep.state = 'approved'));
		UPDATE resources SET read_snapshot_id = annotation_snapshot_id;

		-- A model's redraft of a link's annotation, proposed against the
		-- annotation it had then (base_annotation), from the page as read
		-- then (snapshot_id).
		CREATE TABLE annotation_drafts (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			resource_id INTEGER NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
			state TEXT NOT NULL CHECK (state IN ('queued', 'working', 'ready', 'failed', 'approved', 'rejected')),
			snapshot_id INTEGER REFERENCES snapshots(id) ON DELETE SET NULL,
			base_annotation TEXT NOT NULL DEFAULT '',
			annotation TEXT NOT NULL DEFAULT '',
			model TEXT NOT NULL DEFAULT '',
			prompt_version TEXT NOT NULL DEFAULT '',
			error TEXT NOT NULL DEFAULT '',
			created INTEGER NOT NULL,
			updated INTEGER NOT NULL
		);
		CREATE INDEX annotation_drafts_resource_idx ON annotation_drafts(resource_id, id);
		CREATE INDEX annotation_drafts_state_idx ON annotation_drafts(state, id);

		-- The pages a post was drafted from.
		CREATE TABLE post_draft_sources (
			post_draft_id INTEGER NOT NULL REFERENCES post_drafts(id) ON DELETE CASCADE,
			snapshot_id INTEGER NOT NULL REFERENCES snapshots(id),
			PRIMARY KEY (post_draft_id, snapshot_id)
		);
	`},
	{SequenceId: 17, Sql: `
		-- When research read each page. A page read again with the same
		-- text is not kept again, so its snapshot may be older.
		ALTER TABLE research_sources ADD COLUMN read INTEGER;
		UPDATE research_sources SET read = (SELECT fetched FROM snapshots WHERE id = research_sources.snapshot_id);
	`},
	{SequenceId: 18, Sql: `
		-- Why a found page was set aside rather than proposed: 'off_topic'
		-- or 'unreadable'. Empty for every other submission.
		ALTER TABLE submissions ADD COLUMN set_aside TEXT NOT NULL DEFAULT '';
		UPDATE submissions SET set_aside = 'off_topic' WHERE state = 'done' AND error LIKE 'Off topic: %';
		-- How many of a run's pages could not be read.
		ALTER TABLE search_runs ADD COLUMN unreadable INTEGER NOT NULL DEFAULT 0;
	`},
	{SequenceId: 19, Sql: `
		-- Where an entry is: most have one location, some several, and some,
		-- such as unbuilt designs, none. Coordinates are WGS 84 decimal
		-- degrees.
		CREATE TABLE entry_locations (
			entry_id INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
			latitude REAL NOT NULL CHECK (latitude BETWEEN -90 AND 90),
			longitude REAL NOT NULL CHECK (longitude BETWEEN -180 AND 180),
			label TEXT NOT NULL DEFAULT '',
			position INTEGER NOT NULL,
			PRIMARY KEY (entry_id, latitude, longitude)
		);

		-- A proposed entry's locations, as JSON.
		ALTER TABLE entry_proposals ADD COLUMN locations TEXT NOT NULL DEFAULT '[]';
	`},
	{SequenceId: 20, Sql: `
		-- A location suggested for an entry that had none, waiting for
		-- review. Each is suggested once, whatever became of it.
		CREATE TABLE location_proposals (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			entry_id INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
			state TEXT NOT NULL CHECK (state IN ('pending', 'approved', 'rejected')),
			latitude REAL NOT NULL CHECK (latitude BETWEEN -90 AND 90),
			longitude REAL NOT NULL CHECK (longitude BETWEEN -180 AND 180),
			created INTEGER NOT NULL,
			reviewed INTEGER,
			UNIQUE (entry_id, latitude, longitude)
		);
		CREATE INDEX location_proposals_state_idx ON location_proposals(state, entry_id);

		-- What a run asks Wikidata for: the portal's works, or the
		-- locations of the works known already that have none.
		ALTER TABLE seed_runs ADD COLUMN kind TEXT NOT NULL DEFAULT 'works' CHECK (kind IN ('works', 'locations'));
	`},
	{SequenceId: 21, Sql: `
		-- The model and prompt that drafted a proposed image's description,
		-- or why none could be drafted. Both are empty until it was tried.
		ALTER TABLE images ADD COLUMN described_by TEXT NOT NULL DEFAULT '';
		ALTER TABLE images ADD COLUMN description_error TEXT NOT NULL DEFAULT '';
	`},
	{SequenceId: 22, Sql: `
		-- Where an import looks: at the address in url, or at Openverse for
		-- the entry's names, when url is the same search on its site.
		ALTER TABLE image_imports ADD COLUMN source TEXT NOT NULL DEFAULT 'address'
			CHECK (source IN ('address', 'openverse'));
	`},
	{SequenceId: 23, Sql: `
		-- Where an image came from: a curator's upload, or an image_imports
		-- source. Until now, pictures were taken from addresses only.
		ALTER TABLE images RENAME COLUMN made_by TO source;
		UPDATE images SET source = CASE source WHEN 'curator' THEN 'upload' ELSE 'address' END;
		ALTER TABLE rejected_image_files ADD COLUMN source TEXT NOT NULL DEFAULT 'address';
	`},
	{SequenceId: 24, Sql: `
		-- Wikimedia Commons is a source of works, and its categories one of
		-- pictures. SQLite cannot change a CHECK constraint, so the tables
		-- are made anew. pictured counts the entries a run looks for
		-- pictures of.
		CREATE TABLE seed_runs_new (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			kind TEXT NOT NULL CHECK (kind IN ('works', 'locations', 'commons')),
			state TEXT NOT NULL CHECK (state IN ('queued', 'working', 'done', 'failed')),
			found INTEGER NOT NULL DEFAULT 0,
			proposed INTEGER NOT NULL DEFAULT 0,
			pictured INTEGER NOT NULL DEFAULT 0,
			error TEXT NOT NULL DEFAULT '',
			created INTEGER NOT NULL,
			updated INTEGER NOT NULL
		);
		INSERT INTO seed_runs_new (id, kind, state, found, proposed, error, created, updated)
			SELECT id, kind, state, found, proposed, error, created, updated FROM seed_runs;
		DROP TABLE seed_runs;
		ALTER TABLE seed_runs_new RENAME TO seed_runs;

		CREATE TABLE image_imports_new (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			entry_id INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
			source TEXT NOT NULL CHECK (source IN ('address', 'openverse', 'commons')),
			url TEXT NOT NULL,
			state TEXT NOT NULL CHECK (state IN ('queued', 'working', 'done', 'failed')),
			proposed INTEGER NOT NULL DEFAULT 0,
			error TEXT NOT NULL DEFAULT '',
			created INTEGER NOT NULL,
			updated INTEGER NOT NULL
		);
		INSERT INTO image_imports_new (id, entry_id, source, url, state, proposed, error, created, updated)
			SELECT id, entry_id, source, url, state, proposed, error, created, updated FROM image_imports;
		DROP TABLE image_imports;
		ALTER TABLE image_imports_new RENAME TO image_imports;
		CREATE INDEX image_imports_state_idx ON image_imports(state, id);
	`},
}
