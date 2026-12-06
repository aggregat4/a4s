package syncapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aggregat4/a4s/apps/notes/server/internal/registry"
	"github.com/aggregat4/a4s/apps/notes/server/internal/rga"
	"github.com/aggregat4/a4s/apps/notes/server/internal/store"
	"github.com/aggregat4/a4s/pkg/auth/session"
)

const noteID = "01JD0000000000000000000000"

type server struct {
	t *testing.T
	*httptest.Server
}

func newServer(t *testing.T) server {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	mux := http.NewServeMux()
	Register(mux, db)
	RegisterDev(mux, db)
	s := httptest.NewServer(session.DevCookieUserMiddleware(mux))
	t.Cleanup(s.Close)
	return server{t, s}
}

// do sends a request as user ("" for signed out) and decodes the answer.
func (s server) do(user, method, path string, body any, out any) int {
	s.t.Helper()
	var reader *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			s.t.Fatal(err)
		}
		reader = bytes.NewReader(b)
	} else {
		reader = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, s.URL+path, reader)
	if err != nil {
		s.t.Fatal(err)
	}
	if user != "" {
		req.AddCookie(&http.Cookie{Name: session.DevUserCookie, Value: user})
	}
	res, err := s.Client().Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer res.Body.Close()
	if out != nil {
		if err := json.NewDecoder(res.Body).Decode(out); err != nil {
			s.t.Fatalf("%s %s: %v", method, path, err)
		}
	}
	return res.StatusCode
}

func (s server) push(user string, ops ...Envelope) (int, ErrorResponse) {
	s.t.Helper()
	var e ErrorResponse
	status := s.do(user, http.MethodPost, "/sync/push", PushRequest{Account: user, Ops: ops}, &e)
	return status, e
}

func (s server) pull(user string, since int64) PullResponse {
	s.t.Helper()
	var p PullResponse
	if status := s.do(user, http.MethodGet, fmt.Sprintf("/sync/pull?since=%d&clientId=tab1", since), nil, &p); status != http.StatusOK {
		s.t.Fatalf("pull: %d", status)
	}
	return p
}

func envelope(t *testing.T, scope, resource string, payload any, actor string, clock int64) Envelope {
	t.Helper()
	b, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return Envelope{Scope: scope, ResourceID: resource, Actor: actor, Clock: clock, WallTime: "2026-11-25T09:14:03+01:00", Payload: b}
}

// A note's createNote and its first text, as a client makes them.
func newNote(t *testing.T, actor, text string) []Envelope {
	t.Helper()
	create := registry.New(actor).Create(noteID, registry.Metadata{CreatedAt: "2026-11-25T09:14:03+01:00", TimeZone: "Europe/Brussels", Device: "desktop", Source: "typed", Context: "all"})
	insert := rga.NewDocument(actor).Insert(rga.RootID(), text)
	return []Envelope{
		envelope(t, "registry", "registry", create, actor, create.Lamport),
		envelope(t, "note", noteID, insert, actor, insert.Lamport),
	}
}

func TestPushedOperationsArePulledInOrder(t *testing.T) {
	s := newServer(t)
	ops := newNote(t, "actorA", "Hello")
	if status, e := s.push("ann", ops...); status != http.StatusOK {
		t.Fatalf("push: %d %v", status, e)
	}
	p := s.pull("ann", 0)
	if len(p.Ops) != 2 || p.More || p.Latest != p.Ops[1].ServerSeq || p.Generation == "" {
		t.Fatalf("pull = %+v", p)
	}
	for i, op := range p.Ops {
		if op.Scope != ops[i].Scope || op.Actor != "actorA" || !bytes.Equal(op.Payload, ops[i].Payload) || op.ReceivedAt == "" {
			t.Errorf("op %d = %+v", i, op)
		}
	}
	if p.Ops[0].ServerSeq >= p.Ops[1].ServerSeq {
		t.Error("server sequences do not grow")
	}
	if rest := s.pull("ann", p.Latest); len(rest.Ops) != 0 || rest.Latest != p.Latest {
		t.Errorf("pull after the end = %+v", rest)
	}
}

func TestPushingAgainStoresNothingTwice(t *testing.T) {
	s := newServer(t)
	ops := newNote(t, "actorA", "Hello")
	s.push("ann", ops...)
	s.push("ann", ops...)
	s.push("ann", ops[1])
	if p := s.pull("ann", 0); len(p.Ops) != 2 {
		t.Fatalf("pulled %d ops, want 2", len(p.Ops))
	}
}

func TestEachUserHasTheirOwnNotes(t *testing.T) {
	s := newServer(t)
	s.push("ann", newNote(t, "actorA", "Ann's")...)
	s.push("bob", newNote(t, "actorA", "Bob's")...)
	ann, bob := s.pull("ann", 0), s.pull("bob", 0)
	if len(ann.Ops) != 2 || len(bob.Ops) != 2 {
		t.Fatalf("ann %d ops, bob %d", len(ann.Ops), len(bob.Ops))
	}
	if !strings.Contains(string(bob.Ops[1].Payload), "Bob") || ann.Generation == bob.Generation {
		t.Errorf("bob's pull = %+v", bob)
	}
}

func TestSignedOutRequestsAreRefused(t *testing.T) {
	s := newServer(t)
	for _, r := range []struct{ method, path string }{
		{http.MethodGet, "/api/session"},
		{http.MethodGet, "/sync/pull?since=0"},
		{http.MethodPost, "/sync/push"},
	} {
		var e ErrorResponse
		if status := s.do("", r.method, r.path, PushRequest{}, &e); status != http.StatusUnauthorized || e.Code != CodeSignedOut {
			t.Errorf("%s %s = %d %+v", r.method, r.path, status, e)
		}
	}
	var account SessionResponse
	if status := s.do("ann", http.MethodGet, "/api/session", nil, &account); status != http.StatusOK || account.Account != "ann" {
		t.Errorf("session = %d %+v", status, account)
	}
}

func TestAPushForAnotherAccountStoresNothing(t *testing.T) {
	s := newServer(t)
	var e ErrorResponse
	status := s.do("bob", http.MethodPost, "/sync/push", PushRequest{Account: "ann", Ops: newNote(t, "actorA", "Ann's")}, &e)
	if status != http.StatusConflict || e.Code != CodeAccountMismatch {
		t.Fatalf("push = %d %+v", status, e)
	}
	if p := s.pull("bob", 0); len(p.Ops) != 0 {
		t.Errorf("bob has %d ops", len(p.Ops))
	}
}

func TestAPushWithAnInvalidOperationStoresNothing(t *testing.T) {
	ops := newNote(t, "actorA", "Hello")
	reg := registry.New("actorA")
	reg.Apply(registry.Operation{Type: registry.OpPurgeNote, ActorID: "actorZ", Lamport: 1, NoteID: noteID})
	unanswered := reg.Restore(noteID, 0, registry.Metadata{CreatedAt: "2026-11-25T09:14:03+01:00"}, rga.NewDocument("actorA").ExportState())
	brokenRestore := reg.Restore(noteID, 3, registry.Metadata{CreatedAt: "2026-11-25T09:14:03+01:00"}, rga.State{Format: 99})
	for name, bad := range map[string]func(e *Envelope){
		"unknown scope":       func(e *Envelope) { e.Scope = "list" },
		"actor mismatch":      func(e *Envelope) { e.Actor = "actorB" },
		"clock mismatch":      func(e *Envelope) { e.Clock = 7 },
		"bad note id":         func(e *Envelope) { e.ResourceID = "note-1" },
		"bad wall time":       func(e *Envelope) { e.WallTime = "yesterday" },
		"bad actor":           func(e *Envelope) { e.Actor = "a b" },
		"not an rga op":       func(e *Envelope) { e.Payload = json.RawMessage(`{"type":"insert","actorId":"actorA","lamport":1}`) },
		"restore of no purge": func(e *Envelope) { *e = envelope(t, "registry", "registry", unanswered, "actorA", unanswered.Lamport) },
		"broken restore": func(e *Envelope) {
			*e = envelope(t, "registry", "registry", brokenRestore, "actorA", brokenRestore.Lamport)
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := newServer(t)
			broken := ops[1]
			bad(&broken)
			if status, e := s.push("ann", ops[0], broken); status != http.StatusBadRequest || e.Code != CodeInvalid {
				t.Fatalf("push = %d %+v", status, e)
			}
			if p := s.pull("ann", 0); len(p.Ops) != 0 {
				t.Errorf("stored %d ops", len(p.Ops))
			}
		})
	}
}

func TestALongLogIsPulledInPages(t *testing.T) {
	s := newServer(t)
	doc := rga.NewDocument("actorA")
	after := rga.RootID()
	var ops []Envelope
	for i := 0; i < PageSize+5; i++ {
		op := doc.Insert(after, "x")
		after = rga.ElementID{ActorID: "actorA", Sequence: op.SequenceStart}
		ops = append(ops, envelope(t, "note", noteID, op, "actorA", op.Lamport))
	}
	if status, e := s.push("ann", ops...); status != http.StatusOK {
		t.Fatalf("push: %d %+v", status, e)
	}
	first := s.pull("ann", 0)
	if len(first.Ops) != PageSize || !first.More {
		t.Fatalf("first page: %d ops, more %v", len(first.Ops), first.More)
	}
	second := s.pull("ann", first.Ops[PageSize-1].ServerSeq)
	if len(second.Ops) != 5 || second.More {
		t.Fatalf("second page: %d ops, more %v", len(second.Ops), second.More)
	}
}

func TestACursorFromAnotherGenerationOrPastTheEndIsRefused(t *testing.T) {
	s := newServer(t)
	if status, e := s.push("ann", newNote(t, "actorA", "Hello")...); status != http.StatusOK {
		t.Fatalf("push: %d %+v", status, e)
	}
	p := s.pull("ann", 0)
	for _, path := range []string{
		"/sync/pull?since=1&generation=older",
		fmt.Sprintf("/sync/pull?since=%d&generation=%s", p.Latest+1, p.Generation),
	} {
		var e ErrorResponse
		if status := s.do("ann", http.MethodGet, path, nil, &e); status != http.StatusConflict || e.Code != CodeGenerationMismatch || e.Generation != p.Generation {
			t.Errorf("%s = %d %+v", path, status, e)
		}
	}
	var ok PullResponse
	if status := s.do("ann", http.MethodGet, "/sync/pull?since=0&generation="+p.Generation, nil, &ok); status != http.StatusOK || len(ok.Ops) != 2 {
		t.Errorf("same generation = %d %+v", status, ok)
	}
}

func (s server) bootstrap(user, query string) BootstrapResponse {
	s.t.Helper()
	var b BootstrapResponse
	if status := s.do(user, http.MethodGet, "/sync/bootstrap"+query, nil, &b); status != http.StatusOK {
		s.t.Fatalf("bootstrap: %d", status)
	}
	return b
}

func TestABootstrapHasEveryStoredOperationApplied(t *testing.T) {
	s := newServer(t)
	if b := s.bootstrap("ann", ""); b.Registry != nil || len(b.Notes) != 0 || b.Latest != 0 || b.Next != "" {
		t.Fatalf("empty account: %+v", b)
	}

	ops := newNote(t, "actorA", "Hello")
	s.push("ann", ops...)
	// A second session adds to the note, and pushes the first one's ops again.
	var first rga.Operation
	if err := json.Unmarshal(ops[1].Payload, &first); err != nil {
		t.Fatal(err)
	}
	doc := rga.NewDocument("actorB")
	doc.ApplyRemote(first)
	more := doc.Insert(rga.ElementID{ActorID: "actorA", Sequence: 5}, " world")
	s.push("ann", ops[1], envelope(t, "note", noteID, more, "actorB", more.Lamport))

	b := s.bootstrap("ann", "")
	if b.Latest != s.pull("ann", 0).Latest || b.Generation == "" {
		t.Fatalf("latest %d, generation %q", b.Latest, b.Generation)
	}
	var reg registry.State
	if err := json.Unmarshal(b.Registry, &reg); err != nil {
		t.Fatal(err)
	}
	if n := reg.Notes[noteID]; n == nil || n.Metadata == nil || n.Metadata.Device != "desktop" {
		t.Fatalf("registry = %s", b.Registry)
	}
	if len(b.Notes) != 1 || b.Notes[0].NoteID != noteID {
		t.Fatalf("notes = %+v", b.Notes)
	}
	var state rga.State
	if err := json.Unmarshal(b.Notes[0].State, &state); err != nil {
		t.Fatal(err)
	}
	loaded, err := rga.LoadState("reader", state)
	if err != nil {
		t.Fatal(err)
	}
	if got := loaded.VisibleText(); got != "Hello world" {
		t.Fatalf("text = %q", got)
	}
}

func TestABootstrapOfAnotherGenerationIsRefused(t *testing.T) {
	s := newServer(t)
	var e ErrorResponse
	if status := s.do("ann", http.MethodGet, "/sync/bootstrap?after="+noteID+"&generation=older", nil, &e); status != http.StatusConflict || e.Code != CodeGenerationMismatch {
		t.Fatalf("bootstrap = %d %+v", status, e)
	}
}

func TestADeviceRecoversWhatARestoreLost(t *testing.T) {
	s := newServer(t)
	ops := newNote(t, "actorA", "Hello")
	s.push("ann", ops...)
	kept := s.pull("ann", 0)

	// The device's note gets an edit the server acknowledges, and then
	// loses in a restore from a backup taken before it.
	device := rga.NewDocument("actorB")
	var first rga.Operation
	if err := json.Unmarshal(ops[1].Payload, &first); err != nil {
		t.Fatal(err)
	}
	device.ApplyRemote(first)
	more := device.Insert(rga.ElementID{ActorID: "actorA", Sequence: 5}, " world")
	s.push("ann", envelope(t, "note", noteID, more, "actorB", more.Lamport))
	if status := s.do("ann", http.MethodPost, fmt.Sprintf("/dev/restore?keep=%d", kept.Latest), nil, nil); status != http.StatusNoContent {
		t.Fatalf("restore: %d", status)
	}
	var e ErrorResponse
	if status := s.do("ann", http.MethodGet, "/sync/pull?since=0&generation="+kept.Generation, nil, &e); status != http.StatusConflict || e.Code != CodeGenerationMismatch || e.Generation == kept.Generation {
		t.Fatalf("pull after restore = %d %+v", status, e)
	}

	reg := registry.New("actorA")
	var create registry.Operation
	if err := json.Unmarshal(ops[0].Payload, &create); err != nil {
		t.Fatal(err)
	}
	reg.Apply(create)
	state := reg.ExportState()
	req := RecoverRequest{Account: "ann", Generation: e.Generation, Registry: &state, Notes: []RecoverNote{{NoteID: noteID, State: device.ExportState(), ModifiedAt: "2026-11-25T10:00:00+01:00"}}}
	var ok RecoverResponse
	if status := s.do("ann", http.MethodPost, "/sync/recover", req, &ok); status != http.StatusOK || ok.Generation != e.Generation {
		t.Fatalf("recover = %d %+v", status, ok)
	}
	after := s.pull("ann", 0)
	b := s.bootstrap("ann", "")
	loaded, err := rga.LoadState("reader", mustState(t, b.Notes[0].State))
	if err != nil || loaded.VisibleText() != "Hello world" {
		t.Fatalf("recovered text %q, %v", loaded.VisibleText(), err)
	}
	// The rebuilt insert is the edit as it was made.
	last := after.Ops[len(after.Ops)-1]
	if last.Actor != "actorB" || last.Clock != more.Lamport {
		t.Fatalf("rebuilt op %+v", last)
	}

	// Recovering again, as after an interruption, stores nothing new.
	if status := s.do("ann", http.MethodPost, "/sync/recover", req, &ok); status != http.StatusOK {
		t.Fatalf("recover again = %d", status)
	}
	if again := s.pull("ann", 0); again.Latest != after.Latest {
		t.Fatalf("latest %d after recovering again, was %d", again.Latest, after.Latest)
	}

	req.Generation = kept.Generation
	if status := s.do("ann", http.MethodPost, "/sync/recover", req, &e); status != http.StatusConflict || e.Code != CodeGenerationMismatch {
		t.Fatalf("recover with the old generation = %d %+v", status, e)
	}
	req.Generation, req.Account = ok.Generation, "bob"
	if status := s.do("ann", http.MethodPost, "/sync/recover", req, &e); status != http.StatusConflict || e.Code != CodeAccountMismatch {
		t.Fatalf("recover for another account = %d %+v", status, e)
	}
	req.Account, req.Notes[0].State.Format = "ann", 99
	if status := s.do("ann", http.MethodPost, "/sync/recover", req, &e); status != http.StatusBadRequest || e.Code != CodeInvalid {
		t.Fatalf("recover with a broken state = %d %+v", status, e)
	}
}

func mustState(t *testing.T, raw json.RawMessage) rga.State {
	t.Helper()
	var s rga.State
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	return s
}
