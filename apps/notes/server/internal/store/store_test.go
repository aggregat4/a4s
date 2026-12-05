package store

import (
	"context"
	"testing"
	"time"
)

func TestOldClientCursorsAreDropped(t *testing.T) {
	ctx := context.Background()
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	if _, err := s.Pull(ctx, "ann", "old-tab", 0, 10); err != nil {
		t.Fatal(err)
	}
	now = now.Add(clientRetention - time.Hour)
	if _, err := s.Pull(ctx, "ann", "new-tab", 0, 10); err != nil {
		t.Fatal(err)
	}
	clients := func() []string {
		rows, err := s.db.Query(`SELECT client_id FROM clients ORDER BY client_id`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var ids []string
		for rows.Next() {
			var id string
			_ = rows.Scan(&id)
			ids = append(ids, id)
		}
		return ids
	}
	if got := clients(); len(got) != 2 {
		t.Fatalf("clients = %v", got)
	}
	now = now.Add(2 * time.Hour)
	if _, err := s.Pull(ctx, "ann", "new-tab", 0, 10); err != nil {
		t.Fatal(err)
	}
	if got := clients(); len(got) != 1 || got[0] != "new-tab" {
		t.Fatalf("clients = %v, want only new-tab", got)
	}
}

func TestADatabaseIsKeptAcrossRestarts(t *testing.T) {
	ctx := context.Background()
	path := t.TempDir() + "/notes.db"
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	generation, err := s.Push(ctx, "ann", []Op{{Scope: ScopeNote, ResourceID: "n", Actor: "a", Clock: 1, WallTime: "w", Payload: []byte(`{}`)}})
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	page, err := s.Pull(ctx, "ann", "", 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Ops) != 1 || page.Generation != generation {
		t.Fatalf("after reopening: %+v, generation %q want %q", page, page.Generation, generation)
	}
}
