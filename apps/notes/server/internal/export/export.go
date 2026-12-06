// Package export writes notes as Markdown files (notes-spec §10), the same
// way as the client export, so the server's export opens in Obsidian or any
// Markdown tool. Both pass the fixtures in apps/notes/specs/export-fixtures.
package export

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aggregat4/a4s/apps/notes/server/internal/derive"
	"github.com/aggregat4/a4s/apps/notes/server/internal/registry"
)

// Note is a note to export: its registry entry and its text.
type Note struct {
	ID   string
	Note registry.Note
	Text string
}

// File is an exported note: its path in the export and its content.
type File struct {
	Path string `json:"path"`
	Text string `json:"text"`
}

// Attachment is an attachment to write beside the notes, at the path they
// refer to it by.
type Attachment struct {
	Path string
	Hash string
}

// Missing is an attachment a note refers to that the exporter does not have.
type Missing struct {
	Note string `json:"note"`
	Path string `json:"path"`
}

// reference is an attachment reference as notes write it:
// `](attachments/<sha256>.<ext>)`.
var reference = regexp.MustCompile(`\]\((attachments/([0-9a-f]{64})(?:\.[a-z0-9]{1,10})?)\)`)

// Attachments returns the attachments exported notes refer to, each once at
// the path the notes use, so their links open (notes-spec §10). Those the
// exporter does not have are listed instead, once per note and path.
func Attachments(files []File, has func(hash string) bool) ([]Attachment, []Missing) {
	attachments := []Attachment{}
	missing := []Missing{}
	written := map[string]bool{}
	for _, f := range files {
		missed := map[string]bool{}
		for _, m := range reference.FindAllStringSubmatch(f.Text, -1) {
			path, hash := m[1], m[2]
			switch {
			case has(hash):
				if !written[path] {
					written[path] = true
					attachments = append(attachments, Attachment{Path: path, Hash: hash})
				}
			case !missed[path]:
				missed[path] = true
				missing = append(missing, Missing{Note: f.Path, Path: path})
			}
		}
	}
	return attachments, missing
}

// AttachmentHashes returns the hashes of the attachments a note's text
// refers to, in order, with repeats.
func AttachmentHashes(text string) []string {
	var hashes []string
	for _, m := range reference.FindAllStringSubmatch(text, -1) {
		hashes = append(hashes, m[2])
	}
	return hashes
}

// ReferencedHashes returns the distinct hashes of the attachments exported
// notes refer to, in order.
func ReferencedHashes(files []File) []string {
	var hashes []string
	seen := map[string]bool{}
	for _, f := range files {
		for _, hash := range AttachmentHashes(f.Text) {
			if !seen[hash] {
				seen[hash] = true
				hashes = append(hashes, hash)
			}
		}
	}
	return hashes
}

// Notes in Trash go in this folder, which Obsidian also uses and hides.
const trashFolder = ".trash"

const maxNameLength = 100

// Files returns every created note as a Markdown file, oldest first, each
// with a unique name.
func Files(notes []Note) []File {
	created := make([]Note, 0, len(notes))
	for _, n := range notes {
		if n.Note.Exists() {
			created = append(created, n)
		}
	}
	slices.SortFunc(created, func(a, b Note) int {
		return cmp.Or(instant(a).Compare(instant(b)), cmp.Compare(a.ID, b.ID))
	})
	// Names are compared without case: most file systems ignore it.
	taken := map[string]bool{}
	files := make([]File, 0, len(created))
	for _, n := range created {
		folder := ""
		if n.Note.Trashed.Value {
			folder = trashFolder + "/"
		}
		derived := derive.Derive(n.Text)
		base := fileName(derived.Title)
		path := folder + base + ".md"
		for i := 2; taken[strings.ToLower(path)]; i++ {
			path = folder + base + " " + strconv.Itoa(i) + ".md"
		}
		taken[strings.ToLower(path)] = true
		text := n.Text
		if !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		files = append(files, File{Path: path, Text: frontMatter(n.Note, derived.Tags) + text})
	}
	return files
}

func instant(n Note) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, n.Note.Metadata.CreatedAt)
	return t
}

var (
	// Characters Windows, macOS or Obsidian links do not allow in names.
	forbidden = regexp.MustCompile(`[\\/:*?"<>|#^\[\]\p{Cc}]`)
	// What JavaScript's \s matches, so names are the client's.
	spaces = regexp.MustCompile(`[\t\n\v\f\r\p{Zs}\x{2028}\x{2029}\x{FEFF}]+`)
	// A leading dot hides a file; a trailing one is dropped by Windows.
	dots = regexp.MustCompile(`^\.+|\.+$`)
)

// fileName returns a note's title as a file name that every common file
// system accepts.
func fileName(title string) string {
	cleaned := forbidden.ReplaceAllString(title, " ")
	cleaned = strings.Trim(spaces.ReplaceAllString(cleaned, " "), " ")
	cleaned = strings.Trim(dots.ReplaceAllString(cleaned, ""), " ")
	if r := []rune(cleaned); len(r) > maxNameLength {
		cleaned = strings.Trim(string(r[:maxNameLength]), " ")
	}
	if cleaned == "" {
		return "Untitled"
	}
	return cleaned
}

func frontMatter(n registry.Note, tags []string) string {
	m := n.Metadata
	lines := []string{"---", "created: " + m.CreatedAt}
	if d := n.NoteDate.Value; d != nil {
		lines = append(lines, "date: "+*d)
	}
	lines = append(lines, "timeZone: "+yamlString(m.TimeZone), "device: "+yamlString(m.Device))
	if len(tags) > 0 {
		lines = append(lines, "tags:")
		for _, t := range tags {
			lines = append(lines, "  - "+yamlString(t))
		}
	}
	lines = append(lines, "---", "")
	return strings.Join(lines, "\n")
}

var (
	plain    = regexp.MustCompile(`^\p{L}[\p{L}\p{M}\p{N}_\-/ ]*$`)
	reserved = regexp.MustCompile(`(?i)^(true|false|yes|no|on|off|null|y|n)$`)
)

// yamlString returns s as a YAML string: plain when that cannot be read as
// anything else, else quoted as JSON, which YAML reads.
func yamlString(s string) string {
	if plain.MatchString(s) && !reserved.MatchString(s) && strings.TrimSpace(s) == s {
		return s
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimSuffix(b.String(), "\n")
}

// Write writes files into dir, which must not exist yet, creating the
// folders their paths name, and then the attachments, with the bytes data
// gives for each. Files and folders are only for their owner.
func Write(dir string, files []File, attachments []Attachment, data func(hash string) ([]byte, error)) error {
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	for _, f := range files {
		if folder := path.Dir(f.Path); folder != "." {
			if err := root.MkdirAll(folder, 0o700); err != nil {
				return err
			}
		}
		if err := root.WriteFile(f.Path, []byte(f.Text), 0o600); err != nil {
			return fmt.Errorf("write %s: %w", f.Path, err)
		}
	}
	for _, a := range attachments {
		if err := root.MkdirAll(path.Dir(a.Path), 0o700); err != nil {
			return err
		}
		b, err := data(a.Hash)
		if err != nil {
			return fmt.Errorf("read attachment %s: %w", a.Hash, err)
		}
		if err := root.WriteFile(a.Path, b, 0o600); err != nil {
			return fmt.Errorf("write %s: %w", a.Path, err)
		}
	}
	return nil
}
