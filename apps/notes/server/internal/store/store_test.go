package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/aggregat4/a4s/apps/notes/server/internal/rga"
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
	generation, _, err := s.Push(ctx, "ann", []Op{{Scope: ScopeNote, ResourceID: "n", Actor: "a", Clock: 1, WallTime: "w", Payload: []byte(`{}`)}})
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

func TestABootstrapComesInPagesThatCoverEveryNote(t *testing.T) {
	ctx := context.Background()
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var ops []Op
	for i, id := range []string{"n1", "n2", "n3", "n4", "n5"} {
		op := rga.NewDocument("a").Insert(rga.RootID(), id)
		payload, _ := json.Marshal(op)
		ops = append(ops, Op{Scope: ScopeNote, ResourceID: id, Actor: "a" + id, Clock: int64(i + 1), WallTime: "w", Payload: payload})
	}
	if _, _, err := s.Push(ctx, "ann", ops); err != nil {
		t.Fatal(err)
	}
	var seen []string
	after := ""
	for pages := 0; ; pages++ {
		snap, err := s.Bootstrap(ctx, "ann", after, 2)
		if err != nil {
			t.Fatal(err)
		}
		if pages == 0 && snap.Latest != 5 {
			t.Errorf("latest = %d", snap.Latest)
		}
		for _, n := range snap.Notes {
			seen = append(seen, n.NoteID)
		}
		if snap.Next == "" {
			if pages != 2 {
				t.Errorf("%d pages, want 3", pages+1)
			}
			break
		}
		after = snap.Next
	}
	if fmt.Sprint(seen) != "[n1 n2 n3 n4 n5]" {
		t.Fatalf("notes = %v", seen)
	}
}

func TestANoteIsModifiedWhenItsLatestOperationWasMadeButNotAfterItArrived(t *testing.T) {
	ctx := context.Background()
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 11, 25, 9, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	doc := rga.NewDocument("a")
	push := func(wallTime string, op rga.Operation) {
		t.Helper()
		payload, _ := json.Marshal(op)
		if _, _, err := s.Push(ctx, "ann", []Op{{Scope: ScopeNote, ResourceID: "n1", Actor: "a", Clock: op.Lamport, WallTime: wallTime, Payload: payload}}); err != nil {
			t.Fatal(err)
		}
	}
	modifiedAt := func() time.Time {
		t.Helper()
		snap, err := s.Bootstrap(ctx, "ann", "", 10)
		if err != nil || len(snap.Notes) != 1 {
			t.Fatalf("bootstrap: %v %+v", err, snap)
		}
		return snap.Notes[0].ModifiedAt
	}
	first := doc.Insert(rga.RootID(), "a")
	push("2026-11-25T09:30:00+01:00", first)
	if got, want := modifiedAt(), time.Date(2026, 11, 25, 8, 30, 0, 0, time.UTC); !got.Equal(want) {
		t.Fatalf("modified at %v, want the wall time %v", got, want)
	}
	// A clock that runs a day ahead counts as the time the server received it.
	now = now.Add(time.Hour)
	push("2026-11-26T10:00:00+01:00", doc.Insert(rga.ElementID{ActorID: "a", Sequence: 1}, "b"))
	if got := modifiedAt(); !got.Equal(now) {
		t.Fatalf("modified at %v, want the receive time %v", got, now)
	}
	// An older operation that arrives late changes nothing.
	push("2026-11-24T10:00:00+01:00", doc.Insert(rga.ElementID{ActorID: "a", Sequence: 2}, "c"))
	if got := modifiedAt(); !got.Equal(now) {
		t.Fatalf("modified at %v after an older operation", got)
	}
}

func TestANewUsersFirstBootstrapKeepsItsGeneration(t *testing.T) {
	ctx := context.Background()
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	snap, err := s.Bootstrap(ctx, "ann", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	page, err := s.Pull(ctx, "ann", "", 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if page.Generation != snap.Generation {
		t.Fatalf("pull generation %q, bootstrap %q", page.Generation, snap.Generation)
	}
}

func TestNewGenerationsReplaceEveryUsersGenerationAndKeepTheirData(t *testing.T) {
	ctx := context.Background()
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	users := []string{"ann", "bob"}
	before := map[string]string{}
	for _, u := range users {
		payload, _ := json.Marshal(rga.NewDocument(u).Insert(rga.RootID(), "text"))
		if before[u], _, err = s.Push(ctx, u, []Op{{Scope: ScopeNote, ResourceID: "n", Actor: u, Clock: 1, WallTime: "w", Payload: payload}}); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := s.NewGenerations(ctx); err != nil || n != len(users) {
		t.Fatalf("NewGenerations = %d, %v; want %d users", n, err, len(users))
	}
	for _, u := range users {
		page, err := s.Pull(ctx, u, "", 0, 10)
		if err != nil {
			t.Fatal(err)
		}
		if page.Generation == before[u] || len(page.Ops) != 1 {
			t.Errorf("%s: generation %q (was %q), %d ops; want a new generation and 1 op", u, page.Generation, before[u], len(page.Ops))
		}
	}
}

func TestNewGenerationsRevokeEveryShareToken(t *testing.T) {
	ctx := context.Background()
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_, token, err := s.CreateShareToken(ctx, "ann", "iPhone", "UTC")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.UseShareToken(ctx, token); err != nil {
		t.Fatalf("a new token: %v", err)
	}
	if _, err := s.NewGenerations(ctx); err != nil {
		t.Fatal(err)
	}
	// The backup restored may hold tokens revoked since it was taken.
	if _, _, err := s.UseShareToken(ctx, token); !errors.Is(err, ErrNoShareToken) {
		t.Errorf("after a restore the token gives %v, want ErrNoShareToken", err)
	}
}
