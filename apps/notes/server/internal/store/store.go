// Package store keeps each user's operation log in SQLite (notes-spec §5.1):
// every operation pushed, in the order the server received it, numbered by
// a server sequence. The log is kept in full; nothing is compacted away.
package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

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
}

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
// so pushing again is harmless. It returns the user's generation.
func (s *Store) Push(ctx context.Context, subject string, ops []Op) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()
	userID, generation, err := s.user(ctx, tx, subject)
	if err != nil {
		return "", err
	}
	receivedAt := timestamp(s.now())
	for _, op := range ops {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO ops (user_id, scope, resource_id, actor, clock, wall_time, payload, received_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (user_id, actor, clock, scope, resource_id) DO NOTHING`,
			userID, op.Scope, op.ResourceID, op.Actor, op.Clock, op.WallTime, string(op.Payload), receivedAt); err != nil {
			return "", fmt.Errorf("store op: %w", err)
		}
	}
	return generation, tx.Commit()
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
