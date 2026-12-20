// Package research has a model check an entry against its pages: it reads
// the entry's links again and writes a précis of what they say, where they
// disagree with the entry and what the entry lacks, with every claim cited.
// It also suggests corrections to the entry's fields, which a curator
// applies or not. Research is paid for within the curation limit.
package research

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/draft"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/fetch"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
)

// PromptVersion names the prompt below. Change it with the prompt, so that
// every précis records what it was made with.
const PromptVersion = "research-v1"

// MaxPages bounds how many of an entry's links research reads.
const MaxPages = 8

// ErrNothingToRead is returned when none of an entry's links could be read.
var ErrNothingToRead = errors.New("none of the entry's links could be read, and none was kept from before; find sources first")

// Researcher researches entries.
type Researcher struct {
	store   *store.Store
	fetcher *fetch.Fetcher
	drafter *draft.Drafter
	scope   string
}

// New returns a Researcher that reads pages with fetcher and asks
// drafter's model about them.
func New(db *store.Store, fetcher *fetch.Fetcher, drafter *draft.Drafter, scope string) *Researcher {
	return &Researcher{store: db, fetcher: fetcher, drafter: drafter, scope: scope}
}

// MaxCost is the most one try of research on an entry can cost.
func (r *Researcher) MaxCost() int64 {
	return r.drafter.MaxAskCost(len(systemPrompt) + len(r.scope) + promptAllowance)
}

// promptAllowance bounds, roughly, what a prompt says besides the pages:
// the entry, and each page's address and title.
const promptAllowance = 4000

const systemPrompt = `You check one entry of a small, hand-edited index about one topic: %s

You are given the entry as the index has it, and numbered pages about it. Write a précis of what the pages say, for the curator who checks the entry.

An entry is a work within the topic. Where the work is a building for an older institution, such as a station or a museum that existed before, the entry is about that building, not the institution: its year is the year the building was completed, and the institution's history matters only for telling the two apart.

Rules:
- Use only what the pages say. Do not add facts from elsewhere.
- Write in English, even when pages are in other languages.
- Cite every claim with the number of the page it comes from in square brackets, such as [2]; cite several pages as [1][3].
- "precis": Markdown of at most about 250 words in three paragraphs, each starting with a bold label. "**Agreed:**" what the pages say about the work: how they connect it to the topic, the year, the place, the type of work, and whether it was built, demolished or never realised. "**Disagreements:**" where the pages disagree with the entry or with each other, or "None." When no page connects the work to the topic, say so here first: the entry may be wrong, or its pages may be about something else. "**Missing:**" the few facts that matter to the topic that the pages give and the entry lacks, such as other names, the place, the client or collaborators. Leave out operating details, timetables and statistics.
- "status": "built", "demolished", "unbuilt" (designed but never realised) or "unknown".
- "corrections": changes to the entry's title, year or type that the pages clearly support, as a list of {"field": "title", "year" or "type", "value": the corrected value, "reason": one sentence, "sources": a list of page numbers}. The year is the year the work was completed or first shown, not the year an institution it houses was founded. Leave the list empty when the entry is right, or when the pages disagree among themselves.

Answer with a single JSON object with exactly these keys: precis, status, corrections.`

type answer struct {
	Precis      string       `json:"precis"`
	Status      string       `json:"status"`
	Corrections []correction `json:"corrections"`
}

// correction is a correction as a model writes it: the value may be a
// number or a string.
type correction struct {
	Field   string          `json:"field"`
	Value   json.RawMessage `json:"value"`
	Reason  string          `json:"reason"`
	Sources []int           `json:"sources"`
}

// Research reads an entry's links and has the model write a précis.
func (r *Researcher) Research(ctx context.Context, run store.Research) (store.ResearchResult, error) {
	entry, err := r.store.Entry(ctx, run.EntryID)
	if err != nil {
		return store.ResearchResult{}, err
	}
	if entry.IsDiscarded() {
		return store.ResearchResult{}, errors.New("the entry was discarded")
	}
	reads, err := r.read(ctx, entry.ID)
	if err != nil {
		return store.ResearchResult{}, err
	}

	content, err := r.drafter.Ask(ctx, fmt.Sprintf(systemPrompt, r.scope), r.prompt(entry, reads),
		store.PurposeResearch, "research "+entry.Title)
	if err != nil {
		return store.ResearchResult{}, err
	}
	var a answer
	if err := json.Unmarshal([]byte(content), &a); err != nil {
		return store.ResearchResult{}, fmt.Errorf("the model's answer is not the JSON asked for: %w", err)
	}
	result := check(a, entry, len(reads))
	result.Model = r.drafter.Model()
	result.PromptVersion = PromptVersion
	result.Reads = reads
	return result, nil
}

// read reads an entry's links again, at most MaxPages, falling back on
// the page a link was drafted from when it cannot be read now.
func (r *Researcher) read(ctx context.Context, entryID int64) ([]store.PageRead, error) {
	links, err := r.store.LinkPages(ctx, entryID)
	if err != nil {
		return nil, err
	}
	if len(links) > MaxPages {
		links = links[:MaxPages]
	}
	var reads []store.PageRead
	for _, link := range links {
		page, err := r.fetcher.Fetch(ctx, link.URL)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if read, ok := readOrKept(link, page, err); ok {
			reads = append(reads, read)
		}
	}
	if len(reads) == 0 {
		return nil, ErrNothingToRead
	}
	return reads, nil
}

// readOrKept is a link's page as just read, or, when it could not be
// read, as read before or as its annotation was drafted from. It returns
// false when there is none.
func readOrKept(link store.LinkPage, page fetch.Page, err error) (store.PageRead, bool) {
	if err == nil {
		return store.PageRead{
			Snapshot: store.Snapshot{
				URL: link.URL, FinalURL: page.FinalURL, Fetched: page.Fetched, ContentType: page.ContentType,
				Title: page.Title, Text: page.Text, SHA256: page.SHA256,
			},
			// What a reader sees is the page's text; its bytes change
			// with every advertisement.
			Changed: link.Drafted != nil && link.Drafted.Text != page.Text,
		}, true
	}
	kept, id := link.Read, link.ReadID
	if kept == nil {
		kept, id = link.Drafted, link.DraftedID
	}
	if kept == nil {
		return store.PageRead{}, false
	}
	snapshot := *kept
	snapshot.URL = link.URL
	return store.PageRead{
		Snapshot: snapshot, SnapshotID: id,
		Changed: link.Drafted != nil && link.Drafted.Text != snapshot.Text,
	}, true
}

func (r *Researcher) prompt(entry store.Entry, reads []store.PageRead) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Entry: %s\n", entry.Title)
	if len(entry.Aliases) > 0 {
		fmt.Fprintf(&b, "Other names: %s\n", strings.Join(entry.Aliases, "; "))
	}
	year := "unknown"
	if entry.Year != 0 {
		year = strconv.Itoa(entry.Year)
	}
	fmt.Fprintf(&b, "Year: %s\nType: %s\n", year, orUnknown(entry.Type))
	if entry.Post != "" {
		fmt.Fprintf(&b, "Post:\n%s\n", truncate(entry.Post, 2000))
	}
	share := r.drafter.ResearchChars() / len(reads)
	for i, read := range reads {
		fmt.Fprintf(&b, "\nPage %d\nURL: %s\nTitle: %s\nText:\n%s\n",
			i+1, read.Snapshot.FinalURL, read.Snapshot.Title, truncate(read.Snapshot.Text, share))
	}
	return b.String()
}

// check keeps what the model said within what the curator can use.
func check(a answer, entry store.Entry, pages int) store.ResearchResult {
	result := store.ResearchResult{
		Precis: truncate(strings.TrimSpace(a.Precis), 12000),
		Status: strings.TrimSpace(a.Status),
	}
	if !store.ValidStatus(result.Status) {
		result.Status = "unknown"
	}
	seen := map[string]bool{}
	for _, c := range a.Corrections {
		field := strings.TrimSpace(c.Field)
		value := rawValue(c.Value)
		if seen[field] || value == "" || utf8.RuneCountInString(value) > 300 {
			continue
		}
		switch field {
		case "title":
			if value == entry.Title {
				continue
			}
		case "type":
			if strings.EqualFold(value, entry.Type) {
				continue
			}
		case "year":
			year, err := strconv.Atoi(value)
			if err != nil || year < 1 || year > 3000 || year == entry.Year {
				continue
			}
			value = strconv.Itoa(year)
		default:
			continue
		}
		var sources []int
		for _, n := range c.Sources {
			if n >= 1 && n <= pages {
				sources = append(sources, n)
			}
		}
		seen[field] = true
		result.Corrections = append(result.Corrections, store.Correction{
			Field: field, Value: value, Reason: truncate(strings.TrimSpace(c.Reason), 500), Sources: sources,
		})
	}
	return result
}

// rawValue reads a JSON string or number as text.
func rawValue(raw json.RawMessage) string {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return strings.TrimSpace(s)
	}
	var n json.Number
	if err := json.Unmarshal(raw, &n); err == nil {
		return n.String()
	}
	return ""
}

func orUnknown(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}

func truncate(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}
