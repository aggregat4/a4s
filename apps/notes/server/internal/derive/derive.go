// Package derive computes the values Notes derives from a note's text: its
// title, its tags and its word count (apps/notes/specs/notes-spec.md §4.1,
// §4.2 and §5.4). The TypeScript client implements the same rules; both pass
// the fixtures in apps/notes/specs/derive-fixtures.
package derive

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Version identifies the derivation rules. It changes whenever a rule
// changes, so that stored results of older rules are derived again.
const Version = 1

// Result is what a note's text derives to.
type Result struct {
	Title     string   `json:"title"`
	Tags      []string `json:"tags"`
	WordCount int      `json:"wordCount"`
}

// Derive computes the title, tags and word count of a note's text.
func Derive(text string) Result {
	lines := splitLines(text)
	res := Result{Title: Title(lines), Tags: []string{}}
	seen := map[string]bool{}
	for _, line := range proseLines(lines) {
		for _, tag := range lineTags(line) {
			if !seen[tag] {
				seen[tag] = true
				res.Tags = append(res.Tags, tag)
			}
		}
	}
	res.WordCount = wordCount(text)
	return res
}

// splitLines splits text at "\n", dropping a "\r" before it.
func splitLines(text string) []string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSuffix(l, "\r")
	}
	return lines
}

// Title returns the first line that is not empty once heading markers and
// surrounding whitespace are removed.
func Title(lines []string) string {
	for _, line := range lines {
		if t := trimSpace(stripHeading(line)); t != "" {
			return t
		}
	}
	return ""
}

// stripHeading removes an ATX heading marker: up to three spaces, one to six
// "#", then whitespace or the end of the line.
func stripHeading(line string) string {
	rest := line
	for i := 0; i < 3 && strings.HasPrefix(rest, " "); i++ {
		rest = rest[1:]
	}
	n := 0
	for n < len(rest) && rest[n] == '#' {
		n++
	}
	if n == 0 || n > 6 {
		return line
	}
	if n == len(rest) {
		return ""
	}
	if r := []rune(rest[n:])[0]; !isSpace(r) {
		return line
	}
	return rest[n:]
}

// proseLines returns the lines outside fenced code blocks, with code spans
// replaced by spaces.
func proseLines(lines []string) []string {
	var out []string
	var fence rune
	fenceLen := 0
	for _, line := range lines {
		ch, n, info := fenceMarker(line)
		if fence != 0 {
			if ch == fence && n >= fenceLen && trimSpace(info) == "" {
				fence = 0
			}
			continue
		}
		if n > 0 && (ch == '~' || !strings.ContainsRune(info, '`')) {
			fence, fenceLen = ch, n
			continue
		}
		out = append(out, blankCodeSpans(line))
	}
	return out
}

// fenceMarker reports a code fence at the start of a line: up to three
// spaces, then at least three backticks or tildes. It returns the fence
// character, its length and the rest of the line.
func fenceMarker(line string) (rune, int, string) {
	rest := line
	for i := 0; i < 3 && strings.HasPrefix(rest, " "); i++ {
		rest = rest[1:]
	}
	if rest == "" || (rest[0] != '`' && rest[0] != '~') {
		return 0, 0, ""
	}
	ch := rest[0]
	n := 0
	for n < len(rest) && rest[n] == ch {
		n++
	}
	if n < 3 {
		return 0, 0, ""
	}
	return rune(ch), n, rest[n:]
}

// blankCodeSpans replaces every code span, delimiters included, with spaces.
// A code span opens with a run of backticks and closes with the next run of
// the same length on the same line; a run without a match is literal text.
func blankCodeSpans(line string) string {
	runes := []rune(line)
	runAt := func(i int) int {
		n := 0
		for i+n < len(runes) && runes[i+n] == '`' {
			n++
		}
		return n
	}
	for i := 0; i < len(runes); {
		n := runAt(i)
		if n == 0 {
			i++
			continue
		}
		end := -1
		for j := i + n; j < len(runes); {
			m := runAt(j)
			if m == 0 {
				j++
				continue
			}
			if m == n {
				end = j + m
				break
			}
			j += m
		}
		if end < 0 {
			i += n
			continue
		}
		for k := i; k < end; k++ {
			runes[k] = ' '
		}
		i = end
	}
	return string(runes)
}

// lineTags returns the tags in one line of prose, in order of appearance.
func lineTags(line string) []string {
	runes := []rune(line)
	var tags []string
	for i := 0; i < len(runes); i++ {
		if runes[i] != '#' || (i > 0 && !isSpace(runes[i-1])) {
			continue
		}
		if i+1 >= len(runes) || !unicode.IsLetter(runes[i+1]) {
			continue
		}
		j := i + 1
		for j < len(runes) && isTagRune(runes[j]) {
			j++
		}
		tag := strings.TrimRight(string(runes[i+1:j]), "/")
		i = j - 1
		if isHexColour(tag) {
			continue
		}
		tags = append(tags, norm.NFC.String(lower(tag)))
	}
	return tags
}

func isTagRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsNumber(r) || r == '-' || r == '_' || r == '/'
}

// isHexColour reports a colour code: 3, 6 or 8 hex digits, at least one of
// them a decimal digit.
func isHexColour(s string) bool {
	if n := len(s); n != 3 && n != 6 && n != 8 {
		return false
	}
	digit := false
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			digit = true
		case (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F'):
		default:
			return false
		}
	}
	return digit
}

// lower lowercases each code point with Unicode's simple case mapping.
func lower(s string) string {
	return strings.Map(unicode.ToLower, s)
}

// isSpace is the whitespace of the derivation rules: space separators (Zs)
// and tab, vertical tab, form feed and carriage return.
func isSpace(r rune) bool {
	return r == '\t' || r == '\v' || r == '\f' || r == '\r' || unicode.Is(unicode.Zs, r)
}

func trimSpace(s string) string {
	return strings.TrimFunc(s, func(r rune) bool { return isSpace(r) || r == '\n' })
}

// wordCount counts maximal runs of letters, combining marks and digits.
func wordCount(text string) int {
	n := 0
	in := false
	for _, r := range text {
		w := unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsNumber(r)
		if w && !in {
			n++
		}
		in = w
	}
	return n
}
