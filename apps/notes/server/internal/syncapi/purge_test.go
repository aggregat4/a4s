package syncapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/aggregat4/a4s/apps/notes/server/internal/registry"
	"github.com/aggregat4/a4s/apps/notes/server/internal/rga"
	"github.com/aggregat4/a4s/apps/notes/server/internal/store"
)

var metadata = registry.Metadata{CreatedAt: "2026-11-25T09:14:03+01:00", TimeZone: "Europe/Brussels", Device: "desktop", Source: "typed", Context: "all"}

// device is a client's copy of the note newNote makes: its registry and text.
type device struct {
	t   *testing.T
	reg *registry.Registry
	doc *rga.Document
}

// newDevice is a session that has pulled the note newNote made.
func newDevice(t *testing.T, actor string, note []Envelope) *device {
	t.Helper()
	d := &device{t: t, reg: registry.New(actor), doc: rga.NewDocument(actor)}
	d.pulled(note...)
	return d
}

// pulled applies operations as a pull brings them.
func (d *device) pulled(ops ...Envelope) {
	d.t.Helper()
	for _, e := range ops {
		if e.Scope == "registry" {
			var op registry.Operation
			if err := json.Unmarshal(e.Payload, &op); err != nil {
				d.t.Fatal(err)
			}
			d.reg.Apply(op)
			continue
		}
		var op rga.Operation
		if err := json.Unmarshal(e.Payload, &op); err != nil {
			d.t.Fatal(err)
		}
		d.doc.ApplyRemote(op)
	}
}

func (d *device) registryOp(op registry.Operation) Envelope {
	return envelope(d.t, "registry", "registry", op, op.ActorID, op.Lamport)
}

// edit appends text to the note.
func (d *device) edit(text string) Envelope {
	d.t.Helper()
	elements := d.doc.Elements()
	after := rga.RootID()
	if n := len(elements); n > 0 {
		after = elements[n-1].ID
	}
	op := d.doc.Insert(after, text)
	return envelope(d.t, "note", noteID, op, op.ActorID, op.Lamport)
}

func (d *device) purge() Envelope { return d.registryOp(d.reg.Purge(noteID)) }

func (d *device) restore(purgedAt int64) Envelope {
	return d.registryOp(d.reg.Restore(noteID, purgedAt, metadata, d.doc.ExportState()))
}

// pushed pushes and returns the purged notes the server asks to restore.
func (s server) pushed(user string, ops ...Envelope) []RestoreRequired {
	s.t.Helper()
	var resp PushResponse
	if status := s.do(user, http.MethodPost, "/sync/push", PushRequest{Account: user, Ops: ops}, &resp); status != http.StatusOK {
		s.t.Fatalf("push: %d", status)
	}
	if resp.RestoreRequired == nil {
		s.t.Fatal("restoreRequired is missing")
	}
	return resp.RestoreRequired
}

func (s server) text(user string) (string, bool) {
	s.t.Helper()
	for _, n := range s.bootstrap(user, "").Notes {
		if n.NoteID == noteID {
			doc, err := rga.LoadState("reader", mustState(s.t, n.State))
			if err != nil {
				s.t.Fatal(err)
			}
			return doc.VisibleText(), true
		}
	}
	return "", false
}

func (s server) registryNote(user string) (registry.Note, bool) {
	s.t.Helper()
	var state registry.State
	if err := json.Unmarshal(s.bootstrap(user, "").Registry, &state); err != nil {
		s.t.Fatal(err)
	}
	r, err := registry.LoadState("reader", state)
	if err != nil {
		s.t.Fatal(err)
	}
	return r.Note(noteID)
}

// purged pushes a purge from a and returns its server sequence.
func (s server) purged(a *device) int64 {
	s.t.Helper()
	if rr := s.pushed("ann", a.purge()); len(rr) != 0 {
		s.t.Fatalf("a purge asked for restores: %+v", rr)
	}
	p := s.pull("ann", 0)
	return p.Ops[len(p.Ops)-1].ServerSeq
}

func TestAPurgeRemovesTheNoteAndItsOperationsAndEditsAfterItAskForARestore(t *testing.T) {
	s := newServer(t)
	note := newNote(t, "actorA", "Hello")
	s.pushed("ann", note...)
	a, b := newDevice(t, "actorA", note), newDevice(t, "actorB", note)
	edit := b.edit(" world")
	s.pushed("ann", edit)

	a.pulled(edit)
	purgedAt := s.purged(a)
	if p := s.pull("ann", 0); len(p.Ops) != 1 || p.Ops[0].ServerSeq != purgedAt {
		t.Fatalf("the log after the purge = %+v, want only the purge", p.Ops)
	}
	if _, ok := s.text("ann"); ok {
		t.Fatal("a new device gets the purged note's text")
	}
	if _, ok := s.registryNote("ann"); ok {
		t.Fatal("a new device gets the purged note")
	}

	// A device that did not pull the purge edits the note.
	late := b.edit("!")
	if rr := s.pushed("ann", late); !slices.Equal(rr, []RestoreRequired{{NoteID: noteID, PurgedAtServerSeq: purgedAt}}) {
		t.Fatalf("restoreRequired = %+v", rr)
	}
	// Pushing again asks again, and purging again changes nothing.
	if rr := s.pushed("ann", late, b.purge()); len(rr) != 1 {
		t.Fatalf("restoreRequired = %+v", rr)
	}
	if p := s.pull("ann", 0); len(p.Ops) != 1 {
		t.Fatalf("stored %d ops for a purged note", len(p.Ops)-1)
	}
}

func TestARestoreBringsThePurgedNoteBackIntoTrashWithItsEdits(t *testing.T) {
	s := newServer(t)
	note := newNote(t, "actorA", "Hello")
	s.pushed("ann", note...)
	a, b := newDevice(t, "actorA", note), newDevice(t, "actorB", note)
	purgedAt := s.purged(a)

	late := b.edit(" world")
	s.pushed("ann", late)
	// The device pulls the purge, then restores the note, the restore first.
	b.pulled(s.pull("ann", 0).Ops...)
	if rr := s.pushed("ann", b.restore(purgedAt), late); len(rr) != 0 {
		t.Fatalf("restoreRequired = %+v after the restore", rr)
	}
	if text, _ := s.text("ann"); text != "Hello world" {
		t.Fatalf("restored text %q", text)
	}
	if n, ok := s.registryNote("ann"); !ok || !n.Trashed.Value || n.Metadata.CreatedAt != metadata.CreatedAt {
		t.Fatalf("restored note %+v, %v; want it in Trash", n, ok)
	}
	if rr := s.pushed("ann", b.edit("!")); len(rr) != 0 {
		t.Fatalf("an edit after the restore asked for one: %+v", rr)
	}
	if text, _ := s.text("ann"); text != "Hello world!" {
		t.Fatalf("text after the restore %q", text)
	}
}

func TestARestoreIsRefusedOnceAnotherDeviceRestoredOrTheNoteWasPurgedAgain(t *testing.T) {
	s := newServer(t)
	note := newNote(t, "actorA", "Hello")
	s.pushed("ann", note...)
	a, b, c := newDevice(t, "actorA", note), newDevice(t, "actorB", note), newDevice(t, "actorC", note)
	purgedAt := s.purged(a)
	b.pulled(s.pull("ann", 0).Ops...)
	c.pulled(s.pull("ann", 0).Ops...)
	fromB, fromC := b.edit(" from B"), c.edit(" from C")
	s.pushed("ann", b.restore(purgedAt), fromB)

	// C restores too late: its restore is not stored, its edit is.
	before := s.pull("ann", 0).Latest
	if rr := s.pushed("ann", c.restore(purgedAt), fromC); len(rr) != 0 {
		t.Fatalf("restoreRequired = %+v", rr)
	}
	p := s.pull("ann", before)
	if len(p.Ops) != 1 || p.Ops[0].Scope != "note" {
		t.Fatalf("stored %+v, want only C's edit", p.Ops)
	}
	if text, _ := s.text("ann"); text != "Hello from B from C" && text != "Hello from C from B" {
		t.Fatalf("text %q", text)
	}

	// Purged again: a restore answering the first purge is refused, and the
	// edit with it asks for a restore of the second.
	a.pulled(s.pull("ann", purgedAt).Ops...)
	again := s.purged(a)
	stale := c.edit("?")
	rr := s.pushed("ann", c.restore(purgedAt), stale)
	if !slices.Equal(rr, []RestoreRequired{{NoteID: noteID, PurgedAtServerSeq: again}}) {
		t.Fatalf("restoreRequired = %+v, want the second purge %d", rr, again)
	}
	if latest := s.pull("ann", 0).Latest; latest != again {
		t.Fatalf("stored up to %d after the second purge at %d", latest, again)
	}
}

func TestARestoreNotLaterThanThePurgeItAnswersIsRefused(t *testing.T) {
	s := newServer(t)
	note := newNote(t, "actorA", "Hello")
	s.pushed("ann", note...)
	a := newDevice(t, "actorA", note)
	purgedAt := s.purged(a)
	// A device that has not pulled the purge restores with a lower stamp.
	behind := newDevice(t, "actor0", note)
	var e ErrorResponse
	if status := s.do("ann", http.MethodPost, "/sync/push", PushRequest{Account: "ann", Ops: []Envelope{behind.restore(purgedAt)}}, &e); status != http.StatusBadRequest || e.Code != CodeInvalid {
		t.Fatalf("push = %d %+v", status, e)
	}
	if latest := s.pull("ann", 0).Latest; latest != purgedAt {
		t.Fatalf("stored up to %d", latest)
	}
}

func TestPurgingRemovesTheAttachmentsNoOtherNoteRefersTo(t *testing.T) {
	s := newServer(t)
	only, shared := []byte("only in the purged note"), []byte("in both notes")
	for _, data := range [][]byte{only, shared} {
		if status := s.upload("ann", store.Hash(data), "text/plain", data); status != http.StatusNoContent {
			t.Fatalf("upload: %d", status)
		}
	}
	link := func(data []byte) string { return fmt.Sprintf("[f](attachments/%s.txt)\n", store.Hash(data)) }
	note := newNote(t, "actorA", link(only)+link(shared))
	s.pushed("ann", note...)
	// Another note refers to the shared one.
	other := registry.New("actorB").Create("01JD0000000000000000000001", metadata)
	insert := rga.NewDocument("actorB").Insert(rga.RootID(), link(shared))
	s.pushed("ann", envelope(t, "registry", "registry", other, "actorB", other.Lamport), envelope(t, "note", other.NoteID, insert, "actorB", insert.Lamport))

	s.purged(newDevice(t, "actorA", note))
	if got := s.missing("ann", store.Hash(only), store.Hash(shared)); !slices.Equal(got, []string{store.Hash(only)}) {
		t.Fatalf("missing after the purge = %v, want only the purged note's own", got)
	}
}

func TestASimulatedRestoreKeepsThePurgesItsBackupHad(t *testing.T) {
	s := newServer(t)
	note := newNote(t, "actorA", "Hello")
	s.pushed("ann", note...)
	purgedAt := s.purged(newDevice(t, "actorA", note))
	if status := s.do("ann", http.MethodPost, fmt.Sprintf("/dev/restore?keep=%d", purgedAt), nil, nil); status != http.StatusNoContent {
		t.Fatalf("restore: %d", status)
	}
	b := newDevice(t, "actorB", note)
	if rr := s.pushed("ann", b.edit("!")); !slices.Equal(rr, []RestoreRequired{{NoteID: noteID, PurgedAtServerSeq: purgedAt}}) {
		t.Fatalf("restoreRequired = %+v", rr)
	}
}
