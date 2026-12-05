package export

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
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
		// The attachments the exporter has, by hash.
		Available           []string   `json:"available"`
		ExpectedAttachments *[]string  `json:"expectedAttachments"`
		ExpectedMissing     *[]Missing `json:"expectedMissing"`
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
				if c.ExpectedAttachments != nil {
					available := map[string]bool{}
					for _, h := range c.Available {
						available[h] = true
					}
					attachments, missing := Attachments(got, func(hash string) bool { return available[hash] })
					paths := []string{}
					referenced := map[string]bool{}
					for _, a := range attachments {
						paths = append(paths, a.Path)
						if !strings.HasPrefix(a.Path, "attachments/"+a.Hash) {
							t.Errorf("attachment %s is written at %s", a.Hash, a.Path)
						}
						referenced[a.Hash] = true
					}
					if !reflect.DeepEqual(paths, *c.ExpectedAttachments) {
						t.Errorf("attachments = %q, want %q", paths, *c.ExpectedAttachments)
					}
					want := []Missing{}
					if c.ExpectedMissing != nil {
						want = *c.ExpectedMissing
					}
					if !reflect.DeepEqual(missing, want) {
						t.Errorf("missing = %q, want %q", missing, want)
					}
					// Every hash referred to is either written or missing.
					for _, m := range missing {
						referenced[m.Path[len("attachments/"):len("attachments/")+64]] = true
					}
					hashes := ReferencedHashes(got)
					if len(hashes) != len(referenced) {
						t.Errorf("referenced hashes = %q, want those of %q and %q", hashes, attachments, missing)
					}
				}
			})
		}
	}
}

func TestWriteMakesTheFoldersPathsName(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "export")
	files := []File{{Path: "Plan.md", Text: "one\n"}, {Path: ".trash/Old.md", Text: "two\n"}}
	hash := strings.Repeat("a", 64)
	attachments := []Attachment{{Path: "attachments/" + hash + ".png", Hash: hash}}
	data := func(h string) ([]byte, error) { return []byte("bytes of " + h), nil }
	if err := Write(dir, files, attachments, data); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		got, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(f.Path)))
		if err != nil || string(got) != f.Text {
			t.Errorf("%s = %q, %v; want %q", f.Path, got, err, f.Text)
		}
	}
	if got, err := os.ReadFile(filepath.Join(dir, "attachments", hash+".png")); err != nil || string(got) != "bytes of "+hash {
		t.Errorf("attachment = %q, %v", got, err)
	}
	if err := Write(dir, files, nil, data); err == nil {
		t.Error("writing into an existing folder succeeded")
	}
}
