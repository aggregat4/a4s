package rga

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Runner for the shared fixtures in apps/notes/specs/rga-fixtures, per
// specs/rga-spec.md §7. The TypeScript client runs the same files.

type fixtureFile struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Replicas    []struct {
		Operations []Operation `json:"operations"`
	} `json:"replicas"`
	Expected struct {
		Text     string `json:"text"`
		Elements []struct {
			ActorID  string `json:"actorId"`
			Sequence int64  `json:"sequence"`
			Value    string `json:"value"`
			Deleted  bool   `json:"deleted"`
		} `json:"elements"`
		State json.RawMessage `json:"state"`
	} `json:"expected"`
}

func fixturePaths(t *testing.T) []string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("..", "..", "..", "specs", "rga-fixtures", "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatal("no rga fixtures found")
	}
	return paths
}

var pendingWantRe = regexp.MustCompile(`(\d+) pending ops?\b`)

func expectedPending(t *testing.T, f fixtureFile) int {
	t.Helper()
	if !strings.Contains(f.Name, "missing-dependency") {
		return 0
	}
	m := pendingWantRe.FindStringSubmatch(f.Description)
	if m == nil {
		t.Fatalf("fixture %q must document its pending count in the description", f.Name)
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

func TestFixtures(t *testing.T) {
	for _, path := range fixturePaths(t) {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var f fixtureFile
		if err := json.Unmarshal(data, &f); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		t.Run(f.Name, func(t *testing.T) { runFixture(t, f) })
	}
}

func runFixture(t *testing.T, f fixtureFile) {
	if len(f.Replicas) == 0 {
		t.Fatal("fixture has no replicas")
	}
	wantPending := expectedPending(t, f)
	docs := make([]*Document, len(f.Replicas))
	for i, replica := range f.Replicas {
		docs[i] = NewDocument(f.Name + "-runner")
		for _, op := range replica.Operations {
			docs[i].ApplyRemote(op)
		}
	}
	for i, doc := range docs {
		if got := doc.VisibleText(); got != f.Expected.Text {
			t.Errorf("replica %d: text = %q, want %q", i, got, f.Expected.Text)
		}
		if got := doc.PendingCount(); got != wantPending {
			t.Errorf("replica %d: pending = %d, want %d", i, got, wantPending)
		}
		assertSameElements(t, "replica "+strconv.Itoa(i), doc.Elements(), docs[0].Elements())
	}
	for i, doc := range docs {
		got := doc.Elements()
		if len(f.Expected.Elements) == 0 {
			break
		}
		if len(got) != len(f.Expected.Elements) {
			t.Errorf("replica %d: %d elements, want %d", i, len(got), len(f.Expected.Elements))
			continue
		}
		for j, want := range f.Expected.Elements {
			el := got[j]
			if el.ID.ActorID != want.ActorID || el.ID.Sequence != want.Sequence || string(el.Value) != want.Value || el.Deleted != want.Deleted {
				t.Errorf("replica %d: element %d = %s:%d %q deleted=%v, want %s:%d %q deleted=%v", i, j,
					el.ID.ActorID, el.ID.Sequence, string(el.Value), el.Deleted, want.ActorID, want.Sequence, want.Value, want.Deleted)
			}
		}
	}
	for i, doc := range docs {
		state := doc.ExportState()
		if len(f.Expected.State) > 0 {
			assertJSONEqual(t, "replica "+strconv.Itoa(i)+" state", state, f.Expected.State)
		}
		assertRoundTrip(t, doc, f.Name+"-reloaded")
	}
}

// assertRoundTrip saves the document, loads it through JSON and checks that
// nothing changed.
func assertRoundTrip(t *testing.T, doc *Document, actor string) *Document {
	t.Helper()
	data, err := json.Marshal(doc.ExportState())
	if err != nil {
		t.Fatal(err)
	}
	var s State
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadState(actor, s)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := loaded.VisibleText(), doc.VisibleText(); got != want {
		t.Errorf("after reload: text = %q, want %q", got, want)
	}
	assertSameElements(t, "after reload", loaded.Elements(), doc.Elements())
	if got, want := loaded.PendingCount(), doc.PendingCount(); got != want {
		t.Errorf("after reload: pending = %d, want %d", got, want)
	}
	if got, want := loaded.Lamport(), doc.Lamport(); got != want {
		t.Errorf("after reload: lamport = %d, want %d", got, want)
	}
	assertJSONEqual(t, "state after reload", loaded.ExportState(), data)
	return loaded
}

func assertSameElements(t *testing.T, label string, got, want []Element) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%s: %d elements, want %d", label, len(got), len(want))
		return
	}
	for j := range want {
		if got[j] != want[j] {
			t.Errorf("%s: element %d = %+v, want %+v", label, j, got[j], want[j])
			return
		}
	}
}

func assertJSONEqual(t *testing.T, label string, got any, want []byte) {
	t.Helper()
	gotData, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var g, w any
	if err := json.Unmarshal(gotData, &g); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(want, &w); err != nil {
		t.Fatal(err)
	}
	gn, _ := json.Marshal(g)
	wn, _ := json.Marshal(w)
	if string(gn) != string(wn) {
		t.Errorf("%s:\n got %s\nwant %s", label, gn, wn)
	}
}
