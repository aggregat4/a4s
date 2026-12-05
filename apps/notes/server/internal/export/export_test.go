package export

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/aggregat4/a4s/apps/notes/server/internal/registry"
)

// Runner for the shared fixtures in apps/notes/specs/export-fixtures, which
// the client's export passes too.

type fixtureNote struct {
	NoteID    string  `json:"noteId"`
	Text      string  `json:"text"`
	CreatedAt *string `json:"createdAt"`
	TimeZone  string  `json:"timeZone"`
	Device    string  `json:"device"`
	NoteDate  *string `json:"noteDate"`
	Trashed   bool    `json:"trashed"`
}

type fixtureFile struct {
	Cases []struct {
		Name          string        `json:"name"`
		Notes         []fixtureNote `json:"notes"`
		Expected      *[]File       `json:"expected"`
		ExpectedPaths *[]string     `json:"expectedPaths"`
	} `json:"cases"`
}

func (n fixtureNote) note() Note {
	var entry registry.Note
	if n.CreatedAt != nil {
		entry.Metadata = &registry.Metadata{
			CreatedAt: *n.CreatedAt,
			TimeZone:  or(n.TimeZone, "Europe/Brussels"),
			Device:    or(n.Device, "desktop"),
			Source:    "typed",
			Context:   "all",
		}
	}
	entry.NoteDate.Value = n.NoteDate
	entry.Trashed.Value = n.Trashed
	return Note{ID: n.NoteID, Note: entry, Text: n.Text}
}

func or(s, otherwise string) string {
	if s == "" {
		return otherwise
	}
	return s
}

func TestFixtures(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("..", "..", "..", "specs", "export-fixtures", "*.json"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no export fixtures found: %v", err)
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
		for _, c := range f.Cases {
			t.Run(filepath.Base(path)+"/"+c.Name, func(t *testing.T) {
				notes := make([]Note, len(c.Notes))
				for i, n := range c.Notes {
					notes[i] = n.note()
				}
				got := Files(notes)
				if c.Expected != nil && !reflect.DeepEqual(got, *c.Expected) {
					t.Errorf("files = %q, want %q", got, *c.Expected)
				}
				if c.ExpectedPaths != nil {
					var paths []string
					for _, f := range got {
						paths = append(paths, f.Path)
					}
					if !reflect.DeepEqual(paths, *c.ExpectedPaths) {
						t.Errorf("paths = %q, want %q", paths, *c.ExpectedPaths)
					}
				}
			})
		}
	}
}

func TestWriteMakesTheFoldersPathsName(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "export")
	files := []File{{Path: "Plan.md", Text: "one\n"}, {Path: ".trash/Old.md", Text: "two\n"}}
	if err := Write(dir, files); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		got, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(f.Path)))
		if err != nil || string(got) != f.Text {
			t.Errorf("%s = %q, %v; want %q", f.Path, got, err, f.Text)
		}
	}
	if err := Write(dir, files); err == nil {
		t.Error("writing into an existing folder succeeded")
	}
}
