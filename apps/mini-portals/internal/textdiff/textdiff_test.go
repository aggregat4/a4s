package textdiff

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// show writes a diff as text, with [-deleted-] and {+inserted+} parts.
func show(parts []Part) string {
	var b strings.Builder
	for _, p := range parts {
		switch p.Op {
		case Deleted:
			b.WriteString("[-" + p.Text + "-]")
		case Inserted:
			b.WriteString("{+" + p.Text + "+}")
		default:
			b.WriteString(p.Text)
		}
	}
	return b.String()
}

func TestDiff(t *testing.T) {
	for name, c := range map[string]struct{ old, new, want string }{
		"same":        {"A chapel.\n", "A chapel.\n", "A chapel.\n"},
		"from empty":  {"", "A chapel.", "{+A chapel.+}"},
		"to empty":    {"A chapel.", "", "[-A chapel.-]"},
		"one word":    {"A chapel in Osaka.", "A chapel in Ibaraki.", "A chapel in [-Osaka.-]{+Ibaraki.+}"},
		"added line":  {"A chapel.\n", "A chapel.\nIt has a cross.\n", "A chapel.\n{+It has a cross.\n+}"},
		"two changes": {"One two three four", "One 2 three 4", "One [-two-]{+2+} three [-four-]{+4+}"},
		"line between": {
			"First.\nSecond line here.\nThird.\n",
			"First.\nSecond line there.\nThird.\n",
			"First.\nSecond line [-here.-]{+there.+}\nThird.\n",
		},
	} {
		assert.Equal(t, c.want, show(Diff(c.old, c.new)), name)
	}
}

func TestDiffPutsTheVersionsBackTogether(t *testing.T) {
	old := "The Church of the Light is in Ibaraki.\n\nIt was completed in 1989.\n"
	new := "The Church of the Light, in Ibaraki, was completed in 1989.\n\nDaylight enters through a cross.\n"
	var a, b strings.Builder
	for _, p := range Diff(old, new) {
		if p.Op != Inserted {
			a.WriteString(p.Text)
		}
		if p.Op != Deleted {
			b.WriteString(p.Text)
		}
	}
	assert.Equal(t, old, a.String())
	assert.Equal(t, new, b.String())
}
