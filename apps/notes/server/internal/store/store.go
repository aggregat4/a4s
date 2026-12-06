// Package store keeps each user's operation log in SQLite (notes-spec §5.1):
// every operation pushed, in the order the server received it, numbered by
// a server sequence. The log is kept in full; nothing is compacted away,
// and only purging a note removes its operations (notes-spec §4.5).
//
// Next to the log it keeps the state of the registry and of every note,
// with every stored operation applied (notes-spec §5.2), so a new device
// starts from them instead of replaying the log.
package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/aggregat4/a4s/apps/notes/server/internal/registry"
	"github.com/aggregat4/a4s/apps/notes/server/internal/rga"
	"github.com/aggregat4/a4s/pkg/migrations"
	_ "modernc.org/sqlite"
)

// Scopes of operations.
const (
	ScopeRegistry = "registry"
	ScopeNote     = "note"
)

// Op is an operation in the sync envelope. ServerSeq and ReceivedAt are set
// by the server.
type Op struct {
	Scope      string
	ResourceID string
	Actor      string
	Clock      int64
	WallTime   string
	// Payload is the operation as the client sent it, JSON.
	Payload    []byte
	ServerSeq  int64
	ReceivedAt time.Time
}

var schema = []migrations.Migration{
	{SequenceId: 1, Sql: `
CREATE TABLE users (
	id INTEGER PRIMARY KEY,
	subject TEXT NOT NULL UNIQUE,
	-- Replaced when the database is restored from a backup (notes-spec §5.1).
	generation TEXT NOT NULL,
	created_at TEXT NOT NULL
);
CREATE TABLE ops (
	server_seq INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id INTEGER NOT NULL REFERENCES users(id),
	scope TEXT NOT NULL,
	resource_id TEXT NOT NULL,
	actor TEXT NOT NULL,
	clock INTEGER NOT NULL,
	wall_time TEXT NOT NULL,
	payload TEXT NOT NULL,
	received_at TEXT NOT NULL
);
CREATE UNIQUE INDEX ops_dedupe ON ops(user_id, actor, clock, scope, resource_id);
CREATE INDEX ops_user_seq ON ops(user_id, server_seq);
-- The last sequence each session pulled, for diagnostics only.
CREATE TABLE clients (
	user_id INTEGER NOT NULL REFERENCES users(id),
	client_id TEXT NOT NULL,
	last_seen_seq INTEGER NOT NULL,
	seen_at TEXT NOT NULL,
	PRIMARY KEY (user_id, client_id)
);
`},
	{SequenceId: 2, Sql: `
-- The registry and each note with every stored operation applied.
CREATE TABLE registry_states (
	user_id INTEGER PRIMARY KEY REFERENCES users(id),
	state TEXT NOT NULL
);
CREATE TABLE note_states (
	user_id INTEGER NOT NULL REFERENCES users(id),
	note_id TEXT NOT NULL,
	state TEXT NOT NULL,
	PRIMARY KEY (user_id, note_id)
);
`},
	{SequenceId: 3, Sql: `
-- When the note's text last changed (notes-spec §4.6), for new devices.
ALTER TABLE note_states ADD COLUMN modified_at TEXT NOT NULL DEFAULT '';
`},
	{SequenceId: 4, Sql: `
-- Attachments (notes-spec §11), by the SHA-256 of their bytes. after_seq is
-- the user's latest server sequence when one arrived, so a simulated
-- restore loses the attachments that came after its backup.
CREATE TABLE attachments (
	user_id INTEGER NOT NULL REFERENCES users(id),
	hash TEXT NOT NULL,
	media_type TEXT NOT NULL,
	size INTEGER NOT NULL,
	data BLOB NOT NULL,
	after_seq INTEGER NOT NULL,
	created_at TEXT NOT NULL,
	PRIMARY KEY (user_id, hash)
);
`},
	{SequenceId: 5, Sql: `
-- Purged notes (notes-spec §4.5), each with the server sequence of the
-- purge that removed it. A restore answers that purge.
CREATE TABLE tombstones (
	user_id INTEGER NOT NULL REFERENCES users(id),
	note_id TEXT NOT NULL,
	purged_at_seq INTEGER NOT NULL,
	PRIMARY KEY (user_id, note_id)
);
`},
	{SequenceId: 6, Sql: `
-- Share tokens (notes-spec §12), which let the iOS Shortcut create notes.
-- Only the SHA-256 of a token is kept.
CREATE TABLE share_tokens (
	id TEXT PRIMARY KEY,
	user_id INTEGER NOT NULL REFERENCES users(id),
	hash TEXT NOT NULL UNIQUE,
	label TEXT NOT NULL,
	time_zone TEXT NOT NULL,
	created_at TEXT NOT NULL,
	last_used_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX share_tokens_user ON share_tokens(user_id);
`},
}

// The actor the server loads states with. It never makes operations.
const serverActor = "server"

// Sessions not seen for this long are dropped from the client cursors.
const clientRetention = 90 * 24 * time.Hour

// Store is the server's database.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

// Open opens or creates the database at path and brings its schema up to
// date. ":memory:" gives a database for tests.
func Open(path string) (*Store, error) {
	dsn := "file:" + path + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	// One connection: SQLite has one writer, and an in-memory database
	// exists once per connection.
	db.SetMaxOpenConns(1)
	if err := migrations.MigrateSchema(db, schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate database: %w", err)
	}
	return &Store{db: db, now: time.Now}, nil
}

func (s *Store) Close() error { return s.db.Close() }

func newGeneration() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Times are stored in UTC with a fixed width, so they sort as text.
const timeLayout = "2006-01-02T15:04:05.000000000Z"

func timestamp(t time.Time) string { return t.UTC().Format(timeLayout) }

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// user returns the id and generation of the user with an OIDC subject,
// creating the user on first use.
func (s *Store) user(ctx context.Context, q querier, subject string) (int64, string, error) {
	if subject == "" {
		return 0, "", errors.New("store: a user is required")
	}
	if _, err := q.ExecContext(ctx, `INSERT INTO users (subject, generation, created_at) VALUES (?, ?, ?) ON CONFLICT (subject) DO NOTHING`,
		subject, newGeneration(), timestamp(s.now())); err != nil {
		return 0, "", fmt.Errorf("create user: %w", err)
	}
	var id int64
	var generation string
	if err := q.QueryRowContext(ctx, `SELECT id, generation FROM users WHERE subject = ?`, subject).Scan(&id, &generation); err != nil {
		return 0, "", fmt.Errorf("load user: %w", err)
	}
	return id, generation, nil
}

// Generation is the user's current server generation.
func (s *Store) Generation(ctx context.Context, subject string) (string, error) {
	_, generation, err := s.user(ctx, s.db, subject)
	return generation, err
}

// Push stores operations for a user in one transaction. An operation that
// is stored already, by its (actor, clock, scope, resourceId), is skipped,
// so pushing again is harmless. It returns the user's generation, and the
// purged notes the push had operations for, which stored nothing for them
// and need a restore (notes-spec §4.5).
func (s *Store) Push(ctx context.Context, subject string, ops []Op) (string, []RestoreRequired, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = tx.Rollback() }()
	userID, generation, err := s.user(ctx, tx, subject)
	if err != nil {
		return "", nil, err
	}
	restore, err := storeOps(ctx, tx, userID, ops, s.now())
	if err != nil {
		return "", nil, err
	}
	return generation, restore, tx.Commit()
}

// storeOps stores operations received at now that are not stored yet, in
// order, and applies them to the states. It returns the purged notes it
// stored nothing for.
func storeOps(ctx context.Context, tx *sql.Tx, userID int64, ops []Op, now time.Time) ([]RestoreRequired, error) {
	b := newBatch(ctx, tx, userID, now)
	for _, op := range ops {
		if err := b.add(op); err != nil {
			return nil, err
		}
	}
	if err := b.flush(); err != nil {
		return nil, err
	}
	if err := b.collectAttachments(); err != nil {
		return nil, err
	}
	return b.restoreRequired, nil
}

// loadRegistry returns the user's registry, empty when there is none yet.
func loadRegistry(ctx context.Context, tx *sql.Tx, userID int64) (*registry.Registry, error) {
	var stored string
	switch err := tx.QueryRowContext(ctx, `SELECT state FROM registry_states WHERE user_id = ?`, userID).Scan(&stored); {
	case errors.Is(err, sql.ErrNoRows):
		return registry.New(serverActor), nil
	case err != nil:
		return nil, fmt.Errorf("load registry: %w", err)
	}
	var state registry.State
	if err := json.Unmarshal([]byte(stored), &state); err != nil {
		return nil, fmt.Errorf("read registry: %w", err)
	}
	r, err := registry.LoadState(serverActor, state)
	if err != nil {
		return nil, fmt.Errorf("read registry: %w", err)
	}
	return r, nil
}

func saveRegistry(ctx context.Context, tx *sql.Tx, userID int64, r *registry.Registry) error {
	state, err := json.Marshal(r.ExportState())
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO registry_states (user_id, state) VALUES (?, ?)
		ON CONFLICT (user_id) DO UPDATE SET state = excluded.state`, userID, string(state)); err != nil {
		return fmt.Errorf("save registry: %w", err)
	}
	return nil
}

// loadNote returns a note's text and modified time; an empty document and
// "" for a note the user has no state for.
func loadNote(ctx context.Context, tx *sql.Tx, userID int64, noteID string) (*rga.Document, string, error) {
	var stored, modifiedAt string
	switch err := tx.QueryRowContext(ctx, `SELECT state, modified_at FROM note_states WHERE user_id = ? AND note_id = ?`, userID, noteID).Scan(&stored, &modifiedAt); {
	case errors.Is(err, sql.ErrNoRows):
		return rga.NewDocument(serverActor), "", nil
	case err != nil:
		return nil, "", fmt.Errorf("load note %s: %w", noteID, err)
	}
	var state rga.State
	if err := json.Unmarshal([]byte(stored), &state); err != nil {
		return nil, "", fmt.Errorf("read note %s: %w", noteID, err)
	}
	doc, err := rga.LoadState(serverActor, state)
	if err != nil {
		return nil, "", fmt.Errorf("read note %s: %w", noteID, err)
	}
	return doc, modifiedAt, nil
}

func saveNote(ctx context.Context, tx *sql.Tx, userID int64, noteID string, doc *rga.Document, modifiedAt string) error {
	state, err := json.Marshal(doc.ExportState())
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO note_states (user_id, note_id, state, modified_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (user_id, note_id) DO UPDATE SET state = excluded.state, modified_at = excluded.modified_at`, userID, noteID, string(state), modifiedAt); err != nil {
		return fmt.Errorf("save note %s: %w", noteID, err)
	}
	return nil
}

// madeAt is when an operation counts as made: its wall time, but no later
// than receivedAt (notes-spec §4.6), as a stored time.
func madeAt(wallTime string, receivedAt time.Time) string {
	t, err := time.Parse(time.RFC3339, wallTime)
	if err != nil || t.After(receivedAt) {
		t = receivedAt
	}
	return timestamp(t)
}

// applyToRegistry applies registry operations other than purges and
// restores, which a batch applies itself.
func applyToRegistry(ctx context.Context, tx *sql.Tx, userID int64, ops []Op) error {
	r, err := loadRegistry(ctx, tx, userID)
	if err != nil {
		return err
	}
	for _, op := range ops {
		var payload registry.Operation
		if err := json.Unmarshal(op.Payload, &payload); err != nil {
			return fmt.Errorf("registry op: %w", err)
		}
		r.Apply(payload)
	}
	return saveRegistry(ctx, tx, userID, r)
}

// applyToNote applies operations received at receivedAt to a note's state
// and moves its modified time to the latest of their wall times, each no
// later than receivedAt (notes-spec §4.6).
func applyToNote(ctx context.Context, tx *sql.Tx, userID int64, noteID string, ops []Op, receivedAt time.Time) error {
	doc, modifiedAt, err := loadNote(ctx, tx, userID, noteID)
	if err != nil {
		return err
	}
	for _, op := range ops {
		var payload rga.Operation
		if err := json.Unmarshal(op.Payload, &payload); err != nil {
			return fmt.Errorf("note op: %w", err)
		}
		doc.ApplyRemote(payload)
		// Stored times have a fixed width, so they compare as text.
		if t := madeAt(op.WallTime, receivedAt); t > modifiedAt {
			modifiedAt = t
		}
	}
	return saveNote(ctx, tx, userID, noteID, doc, modifiedAt)
}

// NoteState is the saved state of one note (rga-spec §4).
type NoteState struct {
	NoteID string
	State  json.RawMessage
	// ModifiedAt is when the note's text last changed; zero for a note
	// stored before the server kept it.
	ModifiedAt time.Time
}

// Snapshot is a page of a user's states for a new device.
type Snapshot struct {
	Generation string
	// Latest is the server sequence the states include every operation up
	// to. A device pulls from there.
	Latest int64
	// Registry is the registry's state, on the first page only; nil when
	// the user has none yet.
	Registry json.RawMessage
	Notes    []NoteState
	// Next is the note to ask the next page after, "" on the last page.
	Next string
}

// Bootstrap returns the registry's state and the states of up to limit
// notes after the note `after` ("" for the first page), in note id order.
// The states of a page include at least every operation up to the first
// page's Latest; applying an operation again changes nothing, so a device
// that pulls from there misses nothing and loses nothing.
func (s *Store) Bootstrap(ctx context.Context, subject, after string, limit int) (Snapshot, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Snapshot{}, err
	}
	defer func() { _ = tx.Rollback() }()
	userID, generation, err := s.user(ctx, tx, subject)
	if err != nil {
		return Snapshot{}, err
	}
	snap := Snapshot{Generation: generation}
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(server_seq), 0) FROM ops WHERE user_id = ?`, userID).Scan(&snap.Latest); err != nil {
		return Snapshot{}, fmt.Errorf("latest sequence: %w", err)
	}
	if after == "" {
		var state string
		switch err := tx.QueryRowContext(ctx, `SELECT state FROM registry_states WHERE user_id = ?`, userID).Scan(&state); {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return Snapshot{}, fmt.Errorf("load registry: %w", err)
		default:
			snap.Registry = json.RawMessage(state)
		}
	}
	// One more than a page tells whether another page follows.
	rows, err := tx.QueryContext(ctx, `
		SELECT note_id, state, modified_at FROM note_states WHERE user_id = ? AND note_id > ? ORDER BY note_id LIMIT ?`, userID, after, limit+1)
	if err != nil {
		return Snapshot{}, fmt.Errorf("load notes: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var n NoteState
		var state, modifiedAt string
		if err := rows.Scan(&n.NoteID, &state, &modifiedAt); err != nil {
			return Snapshot{}, err
		}
		n.State = json.RawMessage(state)
		if modifiedAt != "" {
			if n.ModifiedAt, err = time.Parse(timeLayout, modifiedAt); err != nil {
				return Snapshot{}, err
			}
		}
		snap.Notes = append(snap.Notes, n)
	}
	if err := rows.Err(); err != nil {
		return Snapshot{}, err
	}
	if len(snap.Notes) > limit {
		snap.Notes = snap.Notes[:limit]
		snap.Next = snap.Notes[limit-1].NoteID
	}
	// The user may be new: keep the generation just made for them.
	return snap, tx.Commit()
}

// Page is a part of a user's log.
type Page struct {
	Generation string
	Ops        []Op
	// Latest is the user's highest server sequence, 0 for an empty log.
	Latest int64
}

// Pull returns at most limit of the user's operations after since, in
// server sequence order, and records how far the client got.
func (s *Store) Pull(ctx context.Context, subject, clientID string, since int64, limit int) (Page, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Page{}, err
	}
	defer func() { _ = tx.Rollback() }()
	userID, generation, err := s.user(ctx, tx, subject)
	if err != nil {
		return Page{}, err
	}
	page := Page{Generation: generation}
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(server_seq), 0) FROM ops WHERE user_id = ?`, userID).Scan(&page.Latest); err != nil {
		return Page{}, fmt.Errorf("latest sequence: %w", err)
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT server_seq, scope, resource_id, actor, clock, wall_time, payload, received_at
		FROM ops WHERE user_id = ? AND server_seq > ? ORDER BY server_seq LIMIT ?`, userID, since, limit)
	if err != nil {
		return Page{}, fmt.Errorf("pull: %w", err)
	}
	for rows.Next() {
		var op Op
		var payload, receivedAt string
		if err := rows.Scan(&op.ServerSeq, &op.Scope, &op.ResourceID, &op.Actor, &op.Clock, &op.WallTime, &payload, &receivedAt); err != nil {
			_ = rows.Close()
			return Page{}, err
		}
		op.Payload = []byte(payload)
		if op.ReceivedAt, err = time.Parse(timeLayout, receivedAt); err != nil {
			_ = rows.Close()
			return Page{}, err
		}
		page.Ops = append(page.Ops, op)
	}
	if err := rows.Close(); err != nil {
		return Page{}, err
	}
	if err := rows.Err(); err != nil {
		return Page{}, err
	}
	if clientID != "" {
		seen := since
		if n := len(page.Ops); n > 0 {
			seen = page.Ops[n-1].ServerSeq
		}
		now := s.now()
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO clients (user_id, client_id, last_seen_seq, seen_at) VALUES (?, ?, ?, ?)
			ON CONFLICT (user_id, client_id) DO UPDATE SET last_seen_seq = excluded.last_seen_seq, seen_at = excluded.seen_at`,
			userID, clientID, seen, timestamp(now)); err != nil {
			return Page{}, fmt.Errorf("record client: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM clients WHERE user_id = ? AND seen_at < ?`, userID, timestamp(now.Add(-clientRetention))); err != nil {
			return Page{}, fmt.Errorf("drop old clients: %w", err)
		}
	}
	return page, tx.Commit()
}
