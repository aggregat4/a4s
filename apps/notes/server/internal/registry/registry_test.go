package registry

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// Runner for the shared fixtures in apps/notes/specs/registry-fixtures.

type fixtureNote struct {
	Metadata Metadata `json:"metadata"`
	NoteDate *string  `json:"noteDate"`
	Filed    bool     `json:"filed"`
	Trashed  bool     `json:"trashed"`
}

type fixtureFile struct {
	Name     string `json:"name"`
	Replicas []struct {
		Operations []Operation `json:"operations"`
	} `json:"replicas"`
	Expected struct {
		Notes  map[string]fixtureNote `json:"notes"`
		Purged []string               `json:"purged"`
		State  json.RawMessage        `json:"state"`
	} `json:"expected"`
}

// view is what a registry shows, in the fixtures' terms.
func view(r *Registry) (map[string]fixtureNote, []string) {
	notes := map[string]fixtureNote{}
	for _, id := range r.NoteIDs() {
		n, _ := r.Note(id)
		notes[id] = fixtureNote{Metadata: *n.Metadata, NoteDate: n.NoteDate.Value, Filed: n.Filed.Value, Trashed: n.Trashed.Value}
	}
	purged := []string{}
	for id := range r.purged {
		purged = append(purged, id)
	}
	slices.Sort(purged)
	return notes, purged
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestFixtures(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("..", "..", "..", "specs", "registry-fixtures", "*.json"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no registry fixtures found: %v", err)
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var f fixtureFile
		if err := json.Unmarshal(data, &f); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		t.Run(f.Name, func(t *testing.T) {
			var states []string
			for i, replica := range f.Replicas {
				r := New("runner")
				for _, op := range replica.Operations {
					if err := op.Validate(); err != nil {
						t.Fatalf("replica %d: %v", i, err)
					}
					r.Apply(op)
				}
				notes, purged := view(r)
				if got, want := mustJSON(t, notes), mustJSON(t, f.Expected.Notes); got != want {
					t.Errorf("replica %d notes:\n got %s\nwant %s", i, got, want)
				}
				if got, want := mustJSON(t, purged), mustJSON(t, f.Expected.Purged); got != want {
					t.Errorf("replica %d purged = %s, want %s", i, got, want)
				}
				states = append(states, mustJSON(t, r.ExportState()))
				if len(f.Expected.State) > 0 {
					var want State
					if err := json.Unmarshal(f.Expected.State, &want); err != nil {
						t.Fatal(err)
					}
					if got, w := states[i], mustJSON(t, want); got != w {
						t.Errorf("replica %d state:\n got %s\nwant %s", i, got, w)
					}
				}
				assertRoundTrip(t, r)
			}
			for i, s := range states {
				if s != states[0] {
					t.Errorf("replica %d state differs from replica 0:\n%s\n%s", i, s, states[0])
				}
			}
		})
	}
}

func assertRoundTrip(t *testing.T, r *Registry) {
	t.Helper()
	data := mustJSON(t, r.ExportState())
	var s State
	if err := json.Unmarshal([]byte(data), &s); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadState("reloaded", s)
	if err != nil {
		t.Fatal(err)
	}
	if got := mustJSON(t, loaded.ExportState()); got != data {
		t.Errorf("state changed through a reload:\n got %s\nwant %s", got, data)
	}
	if loaded.Lamport() != r.Lamport() {
		t.Errorf("lamport after reload = %d, want %d", loaded.Lamport(), r.Lamport())
	}
}

func TestLocalOpsAndWireFormat(t *testing.T) {
	r := New("a")
	create := r.Create("n1", Metadata{CreatedAt: "2026-11-25T09:14:03+01:00", TimeZone: "UTC", Device: "desktop", Source: "typed", Context: "all"})
	unset := r.SetNoteDate("n1", nil)
	got := mustJSON(t, []Operation{create, unset})
	want := `[{"actorId":"a","lamport":1,"metadata":{"createdAt":"2026-11-25T09:14:03+01:00","timeZone":"UTC","device":"desktop","source":"typed","context":"all"},"noteId":"n1","type":"createNote"},` +
		`{"actorId":"a","date":null,"lamport":2,"noteId":"n1","type":"setNoteDate"}]`
	if got != want {
		t.Fatalf("wire format:\n got %s\nwant %s", got, want)
	}
	var back []Operation
	if err := json.Unmarshal([]byte(got), &back); err != nil {
		t.Fatal(err)
	}
	if mustJSON(t, back) != got {
		t.Fatal("ops changed through JSON")
	}
	if op := r.SetTrashed("n1", true); op.Lamport != 3 {
		t.Fatalf("lamport = %d, want 3", op.Lamport)
	}
	if n, _ := r.Note("n1"); !n.Trashed.Value {
		t.Fatal("local op was not applied")
	}
}

func TestValidate(t *testing.T) {
	bad := []Operation{
		{Type: OpCreateNote, ActorID: "a", Lamport: 1, NoteID: "n"},
		{Type: "rename", ActorID: "a", Lamport: 1, NoteID: "n"},
		{Type: OpSetFiled, Lamport: 1, NoteID: "n"},
		{Type: OpSetFiled, ActorID: "a", NoteID: "n"},
		{Type: OpRestoreNote, ActorID: "a", Lamport: 1, NoteID: "n", Metadata: &Metadata{}},
	}
	for _, op := range bad {
		if op.Validate() == nil {
			t.Errorf("accepted %+v", op)
		}
	}
}

// TestPropertyConvergence delivers random creates and register writes from
// several sessions to replicas in shuffled orders with duplicates.
func TestPropertyConvergence(t *testing.T) {
	for seed := range uint64(20) {
		t.Run(fmt.Sprint("seed-", seed), func(t *testing.T) {
			rnd := rand.New(rand.NewPCG(seed, 7))
			var log []Operation
			gens := []*Registry{New("s1"), New("s2"), New("s3")}
			sessions := 3
			for range 120 {
				g := rnd.IntN(len(gens))
				if rnd.Float64() < 0.1 {
					sessions++
					loaded, err := LoadState(fmt.Sprintf("s%d", sessions), gens[g].ExportState())
					if err != nil {
						t.Fatal(err)
					}
					gens[g] = loaded
				}
				for _, op := range log {
					if rnd.Float64() < 0.3 {
						gens[g].Apply(op)
					}
				}
				id := fmt.Sprintf("n%d", rnd.IntN(5))
				var op Operation
				switch rnd.IntN(4) {
				case 0:
					op = gens[g].Create(id, Metadata{CreatedAt: fmt.Sprint(rnd.IntN(3)), Source: "typed"})
				case 1:
					d := fmt.Sprint("2026-0", 1+rnd.IntN(9))
					op = gens[g].SetNoteDate(id, &d)
				case 2:
					op = gens[g].SetFiled(id, rnd.IntN(2) == 0)
				default:
					op = gens[g].SetTrashed(id, rnd.IntN(2) == 0)
				}
				log = append(log, op)
			}
			var want string
			for i := range 3 {
				ops := slices.Clone(log)
				for _, op := range log {
					if rnd.Float64() < 0.1 {
						ops = append(ops, op)
					}
				}
				rnd.Shuffle(len(ops), func(a, b int) { ops[a], ops[b] = ops[b], ops[a] })
				r := New(fmt.Sprint("replica-", i))
				for _, op := range ops {
					r.Apply(op)
				}
				got := mustJSON(t, r.ExportState())
				if i == 0 {
					want = got
				} else if got != want {
					t.Fatalf("replica %d diverged:\n%s\n%s", i, got, want)
				}
			}
		})
	}
}
