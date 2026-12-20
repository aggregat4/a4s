// Package textdiff compares two versions of a text, such as a post and a
// draft of it, word by word within the lines that changed.
package textdiff

import (
	"regexp"
	"strings"
)

// Op says what a part of a diff is.
type Op int

// The parts of a diff.
const (
	Same Op = iota
	Deleted
	Inserted
)

// Part is a run of text the two versions share, or that only one has.
type Part struct {
	Op   Op
	Text string
}

// Changed tells whether the part is in only one version.
func (p Part) Changed() bool { return p.Op != Same }

// IsDeleted tells whether only the old version has the part.
func (p Part) IsDeleted() bool { return p.Op == Deleted }

// IsInserted tells whether only the new version has the part.
func (p Part) IsInserted() bool { return p.Op == Inserted }

// maxCells bounds the work of comparing two sequences, so that a very
// long text is compared coarsely rather than slowly.
const maxCells = 4_000_000

// Diff compares old with new. Lines are compared first; a run of changed
// lines that replaces another is compared word by word.
func Diff(old, new string) []Part {
	a, b := lines(old), lines(new)
	var parts []Part
	for _, run := range compare(a, b) {
		if run.op == Same {
			parts = append(parts, Part{Same, strings.Join(run.a, "")})
			continue
		}
		parts = append(parts, run.parts()...)
	}
	return merge(parts)
}

// lines splits a text after each newline, keeping them.
func lines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.SplitAfter(s, "\n")
}

var word = regexp.MustCompile(`\s+|[^\s]+`)

// run is a stretch of an edit script: shared tokens, or the tokens one
// side has in place of the other's.
type run struct {
	op   Op // Same, or Deleted for a change
	a, b []string
}

// parts compares a changed run word by word.
func (r run) parts() []Part {
	oldWords := word.FindAllString(strings.Join(r.a, ""), -1)
	newWords := word.FindAllString(strings.Join(r.b, ""), -1)
	var parts []Part
	for _, w := range compare(oldWords, newWords) {
		if w.op == Same {
			parts = append(parts, Part{Same, strings.Join(w.a, "")})
			continue
		}
		if len(w.a) > 0 {
			parts = append(parts, Part{Deleted, strings.Join(w.a, "")})
		}
		if len(w.b) > 0 {
			parts = append(parts, Part{Inserted, strings.Join(w.b, "")})
		}
	}
	return parts
}

// compare finds the longest common subsequence of a and b and returns the
// runs between: shared ones, and changes holding what each side has.
func compare(a, b []string) []run {
	// Common ends need no table.
	start := 0
	for start < len(a) && start < len(b) && a[start] == b[start] {
		start++
	}
	endA, endB := len(a), len(b)
	for endA > start && endB > start && a[endA-1] == b[endB-1] {
		endA--
		endB--
	}
	var runs []run
	if start > 0 {
		runs = append(runs, run{op: Same, a: a[:start]})
	}
	runs = append(runs, middle(a[start:endA], b[start:endB])...)
	if endA < len(a) {
		runs = append(runs, run{op: Same, a: a[endA:]})
	}
	return runs
}

func middle(a, b []string) []run {
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	if len(a) == 0 || len(b) == 0 || len(a)*len(b) > maxCells {
		return []run{{op: Deleted, a: a, b: b}}
	}
	// lcs[i][j] is the length of the longest common subsequence of a[i:]
	// and b[j:].
	lcs := make([][]int32, len(a)+1)
	for i := range lcs {
		lcs[i] = make([]int32, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	var runs []run
	change := run{op: Deleted}
	flush := func() {
		if len(change.a) > 0 || len(change.b) > 0 {
			runs = append(runs, change)
			change = run{op: Deleted}
		}
	}
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		switch {
		case a[i] == b[j]:
			flush()
			if n := len(runs); n > 0 && runs[n-1].op == Same {
				runs[n-1].a = append(runs[n-1].a, a[i])
			} else {
				runs = append(runs, run{op: Same, a: []string{a[i]}})
			}
			i++
			j++
		case lcs[i+1][j] >= lcs[i][j+1]:
			change.a = append(change.a, a[i])
			i++
		default:
			change.b = append(change.b, b[j])
			j++
		}
	}
	change.a = append(change.a, a[i:]...)
	change.b = append(change.b, b[j:]...)
	flush()
	return runs
}

// merge joins neighbouring parts of the same kind.
func merge(parts []Part) []Part {
	var merged []Part
	for _, p := range parts {
		if p.Text == "" {
			continue
		}
		if n := len(merged); n > 0 && merged[n-1].Op == p.Op {
			merged[n-1].Text += p.Text
			continue
		}
		merged = append(merged, p)
	}
	return merged
}
