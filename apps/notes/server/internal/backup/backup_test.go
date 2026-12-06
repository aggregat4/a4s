package backup

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/aggregat4/a4s/apps/notes/server/internal/export"
	"github.com/aggregat4/a4s/apps/notes/server/internal/registry"
	"github.com/aggregat4/a4s/apps/notes/server/internal/rga"
	"github.com/aggregat4/a4s/apps/notes/server/internal/store"
)

// writeNote stores a note with text for a user, as a device's push would.
func writeNote(t *testing.T, s *store.Store, subject, noteID, actor, text string) {
	t.Helper()
	created, _ := json.Marshal(registry.New(actor).Create(noteID, registry.Metadata{
		CreatedAt: "2026-11-25T09:14:03+01:00", TimeZone: "Europe/Brussels", Device: "phone", Source: "typed", Context: "all",
	}))
	inserted, _ := json.Marshal(rga.NewDocument(actor).Insert(rga.RootID(), text))
	if _, _, err := s.Push(context.Background(), subject, []store.Op{
		{Scope: store.ScopeRegistry, ResourceID: "registry", Actor: actor, Clock: 1, WallTime: "2026-11-25T09:14:03+01:00", Payload: created},
		{Scope: store.ScopeNote, ResourceID: noteID, Actor: actor, Clock: 1, WallTime: "2026-11-25T09:14:03+01:00", Payload: inserted},
	}); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestABackupHoldsTheDatabaseAndEveryUsersNotesAsMarkdown(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "live.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	writeNote(t, s, "ann", "n1", "a1", "Garden plans\nRoses #house")
	writeNote(t, s, "../bob", "n2", "b1", "Bob's note")
	out := filepath.Join(dir, "backup")
	if err := os.Mkdir(out, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(ctx, s, out); err != nil {
		t.Fatal(err)
	}

	got := readFile(t, filepath.Join(out, Export, "ann", "Garden plans.md"))
	want := "---\ncreated: 2026-11-25T09:14:03+01:00\ntimeZone: Europe/Brussels\ndevice: phone\ntags:\n  - house\n---\nGarden plans\nRoses #house\n"
	if got != want {
		t.Errorf("ann's export = %q, want %q", got, want)
	}
	if got := readFile(t, filepath.Join(out, Export, "%2E.%2Fbob", "Bob's note.md")); got == "" {
		t.Error("bob's export is empty")
	}

	// The copy is a database the server opens, with every operation and the
	// same generation: restoring it is the runbook's work, not the copy's.
	generation, err := s.Generation(ctx, "ann")
	if err != nil {
		t.Fatal(err)
	}
	restored, err := store.Open(filepath.Join(out, Database))
	if err != nil {
		t.Fatal(err)
	}
	page, err := restored.Pull(ctx, "ann", "", 0, 10)
	_ = restored.Close()
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Ops) != 2 || page.Generation != generation {
		t.Errorf("restored copy: %d ops, generation %q; want 2, %q", len(page.Ops), page.Generation, generation)
	}

	// The next run replaces this one, also after a run that stopped halfway.
	writeNote(t, s, "ann", "n3", "a2", "Later")
	if err := os.Mkdir(filepath.Join(out, Export+".new"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(ctx, s, out); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(out, Export, "ann", "Later.md")); got == "" {
		t.Error("the second backup has no new note")
	}
	entries, err := os.ReadDir(out)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if len(names) != 2 || names[0] != Export || names[1] != Database {
		t.Errorf("backup folder holds %q, want only %q and %q", names, Export, Database)
	}
}

func TestABackupExportsTheAttachmentsNotesReferToAndReportsMissingOnes(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "live.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	photo := []byte("a photo")
	kept := store.Hash(photo)
	lost := store.Hash([]byte("never uploaded"))
	if err := s.PutAttachment(ctx, "ann", store.Attachment{Hash: kept, MediaType: "image/png", Data: photo}); err != nil {
		t.Fatal(err)
	}
	// Another user's attachment is not ann's.
	other := []byte("bob's file")
	if err := s.PutAttachment(ctx, "bob", store.Attachment{Hash: store.Hash(other), MediaType: "application/pdf", Data: other}); err != nil {
		t.Fatal(err)
	}
	writeNote(t, s, "ann", "n1", "a1", "Garden\n![rose](attachments/"+kept+".png)\n![map](attachments/"+lost+".png)\n[bob](attachments/"+store.Hash(other)+".pdf)")
	out := filepath.Join(dir, "backup")
	if err := os.Mkdir(out, 0o700); err != nil {
		t.Fatal(err)
	}
	report, err := Run(ctx, s, out)
	if err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(out, Export, "ann", "attachments", kept+".png")); got != string(photo) {
		t.Errorf("exported attachment = %q, want %q", got, photo)
	}
	entries, err := os.ReadDir(filepath.Join(out, Export, "ann", "attachments"))
	if err != nil || len(entries) != 1 {
		t.Errorf("ann's attachments folder holds %d files, %v; want 1", len(entries), err)
	}
	want := map[string][]export.Missing{"ann": {
		{Note: "Garden.md", Path: "attachments/" + lost + ".png"},
		{Note: "Garden.md", Path: "attachments/" + store.Hash(other) + ".pdf"},
	}}
	if !reflect.DeepEqual(report.Missing, want) {
		t.Errorf("missing = %q, want %q", report.Missing, want)
	}
}
