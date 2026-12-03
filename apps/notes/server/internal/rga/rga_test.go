package rga

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestLocalOpsShape(t *testing.T) {
	d := NewDocument("a")
	ins := d.Insert(RootID(), "hé👍")
	if ins.Type != OpInsert || ins.ActorID != "a" || ins.SequenceStart != 1 || ins.After != nil || ins.Lamport != 1 {
		t.Fatalf("insert = %+v", ins)
	}
	last, _ := d.ElementAtOffset(2)
	if last != (ElementID{"a", 3}) {
		t.Fatalf("sequence must count code points: last element = %+v", last)
	}
	del := d.Delete([]ElementID{{"a", 2}})
	if del.Type != OpDelete || del.Sequence != 4 || del.Lamport != 2 {
		t.Fatalf("delete = %+v", del)
	}
	next := d.Insert(last, "!")
	if next.SequenceStart != 5 || next.Lamport != 3 || *next.After != last {
		t.Fatalf("second insert = %+v", next)
	}
	if got := d.VisibleText(); got != "h👍!" {
		t.Fatalf("text = %q", got)
	}
	if off, ok := d.OffsetOfElement(ElementID{"a", 2}); ok {
		t.Fatalf("deleted element has offset %d", off)
	}
	if off, _ := d.OffsetOfElement(last); off != 1 {
		t.Fatalf("offset of 👍 = %d, want 1", off)
	}
	if ins.ID() != "a:1" || del.ID() != "a:4" {
		t.Fatalf("ids = %s, %s", ins.ID(), del.ID())
	}
}

func TestOperationJSONWireFormat(t *testing.T) {
	d := NewDocument("a")
	ins := d.Insert(RootID(), "x")
	del := d.Delete([]ElementID{{"a", 1}})
	got, _ := json.Marshal([]Operation{ins, del})
	want := `[{"type":"insert","actorId":"a","sequenceStart":1,"text":"x","lamport":1},` +
		`{"type":"delete","actorId":"a","sequence":2,"targets":[{"actorId":"a","sequence":1}],"lamport":2}]`
	if string(got) != want {
		t.Fatalf("wire format:\n got %s\nwant %s", got, want)
	}
}

func TestReloadKeepsLamportAfterDelete(t *testing.T) {
	d := NewDocument("a")
	d.Insert(RootID(), "ab")
	del := d.Delete([]ElementID{{"a", 1}, {"a", 2}})
	loaded, err := LoadState("a", d.ExportState())
	if err != nil {
		t.Fatal(err)
	}
	op := loaded.Insert(RootID(), "c")
	if op.Lamport <= del.Lamport {
		t.Fatalf("lamport after reload = %d, must exceed the delete's %d", op.Lamport, del.Lamport)
	}
	if op.SequenceStart != 3 {
		t.Fatalf("same actor after reload continues at sequence %d, want 3", op.SequenceStart)
	}
}

func TestDeleteBeforeInsertSurvivesReload(t *testing.T) {
	d := NewDocument("r")
	d.ApplyRemote(Operation{Type: OpDelete, ActorID: "b", Sequence: 1, Targets: []ElementID{{"a", 1}}, Lamport: 2})
	loaded, err := LoadState("r", d.ExportState())
	if err != nil {
		t.Fatal(err)
	}
	loaded.ApplyRemote(Operation{Type: OpInsert, ActorID: "a", SequenceStart: 1, Text: "xy", Lamport: 1})
	if got := loaded.VisibleText(); got != "y" {
		t.Fatalf("text = %q, want %q", got, "y")
	}
}

func TestTypingSavesAsOneRun(t *testing.T) {
	d := NewDocument("a")
	after := RootID()
	for _, r := range "hello world" {
		op := d.Insert(after, string(r))
		after = ElementID{"a", op.SequenceStart}
	}
	d.Insert(RootID(), "# ")
	s := d.ExportState()
	if len(s.Runs) != 2 {
		t.Fatalf("runs = %+v, want two", s.Runs)
	}
	if r := s.Runs[1]; r.Text != "hello world" || r.LamportStep != 1 {
		t.Fatalf("typed run = %+v", r)
	}
}

func TestLoadRejectsBadState(t *testing.T) {
	for name, s := range map[string]State{
		"format":      {Format: 2},
		"actor index": {Format: 1, Actors: []string{"a"}, Runs: []Run{{Actor: 1, Sequence: 1, After: ActorRef{Actor: -1}, Text: "x"}}},
		"empty text":  {Format: 1, Actors: []string{"a"}, Runs: []Run{{Actor: 0, Sequence: 1, After: ActorRef{Actor: -1}}}},
	} {
		if _, err := LoadState("r", s); err == nil {
			t.Errorf("%s: LoadState accepted a bad state", name)
		}
	}
}

// TestActorGrowth edits one note in 1,000 sessions, each a fresh actor
// loaded from the previous session's saved state (spec §14). The saved state
// grows with the text, not with the number of sessions.
func TestActorGrowth(t *testing.T) {
	const sessions = 1000
	state := NewDocument("start").ExportState()
	var text strings.Builder
	for i := range sessions {
		d, err := LoadState(fmt.Sprintf("s%011d", i), state)
		if err != nil {
			t.Fatal(err)
		}
		end := RootID()
		if n := len([]rune(d.VisibleText())); n > 0 {
			end, _ = d.ElementAtOffset(n - 1)
		}
		word := fmt.Sprintf("w%d ", i%10)
		d.Insert(end, word)
		text.WriteString(word)
		state = d.ExportState()
	}
	if got := len(state.Actors); got != sessions {
		t.Fatalf("actors = %d, want %d", got, sessions)
	}
	if got := len(state.Runs); got != sessions {
		t.Fatalf("runs = %d, want one per session", got)
	}
	data, _ := json.Marshal(state)
	// Per session: a 12-character actor entry and one run of a 3-character
	// word, about 45 bytes. Nothing else may scale with the sessions.
	if perSession := len(data) / sessions; perSession > 60 {
		t.Fatalf("saved state is %d bytes, %d per session", len(data), perSession)
	}
	d, _ := LoadState("last", state)
	if d.VisibleText() != text.String() {
		t.Fatal("text changed through the sessions")
	}
}
