package derive

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// Runner for the shared fixtures in apps/notes/specs/derive-fixtures. Each
// case checks only the fields its expected value names.

type fixtureFile struct {
	Cases []struct {
		Name     string `json:"name"`
		Text     string `json:"text"`
		Expected struct {
			Title     *string   `json:"title"`
			Tags      *[]string `json:"tags"`
			WordCount *int      `json:"wordCount"`
		} `json:"expected"`
	} `json:"cases"`
}

func TestFixtures(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("..", "..", "..", "specs", "derive-fixtures", "*.json"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no derive fixtures found: %v", err)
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
				got := Derive(c.Text)
				if w := c.Expected.Title; w != nil && got.Title != *w {
					t.Errorf("title = %q, want %q", got.Title, *w)
				}
				if w := c.Expected.Tags; w != nil && !slices.Equal(got.Tags, *w) {
					t.Errorf("tags = %q, want %q", got.Tags, *w)
				}
				if w := c.Expected.WordCount; w != nil && got.WordCount != *w {
					t.Errorf("word count = %d, want %d", got.WordCount, *w)
				}
			})
		}
	}
}
