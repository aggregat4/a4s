package research

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
)

// PostPromptVersion names the prompt below. Change it with the prompt, so
// that every draft records what it was made with.
const PostPromptVersion = "post-v1"

// The parts of a post prompt besides the pages are bounded: the current
// post and the précis are cut to these lengths.
const (
	maxPostInPrompt   = 4000
	maxPrecisInPrompt = 12000
)

const postPrompt = `You write the post of one entry in a small, hand-edited index about one topic: %s

A post is a short Markdown text shown above the entry's links. It tells a reader what the work is and what is worth knowing about it, in plain, factual English.

You are given the entry, its current post (possibly empty), the curator's instruction (possibly none), a précis of its pages written earlier (possibly none), and numbered pages about it.

Rules:
- Use only what the pages say. Do not add facts from elsewhere, and leave out what the précis says that no page supports.
- Link claims to the pages they come from with Markdown links on a few words, using the page's URL exactly as given, such as [completed in 1989](https://example.org/page). Link each page at most once a paragraph, on the first claim of it the page supports.
- Leave out operating details such as opening hours, prices, the café or the shop.
- With a current post and no instruction, extend it: keep its sentences unless the pages contradict them, and add what it lacks. With an instruction, follow it.
- At most about 250 words, in short paragraphs. No headings, no lists, no praise words.

Answer with a single JSON object with exactly one key: post.`

// MaxPostCost is the most one try of drafting a post can cost.
func (r *Researcher) MaxPostCost() int64 {
	return r.drafter.MaxAskCost(len(postPrompt) + len(r.scope) + promptAllowance + maxPostInPrompt + maxPrecisInPrompt)
}

// DraftPost has the model draft or extend an entry's post from its latest
// précis and its pages: those the précis was written from, or else its
// links, read again.
func (r *Researcher) DraftPost(ctx context.Context, d store.PostDraft) (store.PostDraftDone, error) {
	entry, err := r.store.Entry(ctx, d.EntryID)
	if err != nil {
		return store.PostDraftDone{}, err
	}
	if entry.IsDiscarded() {
		return store.PostDraftDone{}, errors.New("the entry was discarded")
	}
	all, err := r.store.EntryResearch(ctx, entry.ID)
	if err != nil {
		return store.PostDraftDone{}, err
	}
	var precis *store.Research
	for i := range all {
		if all[i].Done() {
			precis = &all[i]
			break
		}
	}
	var pages []store.Snapshot
	if precis != nil {
		if pages, err = r.store.ResearchSnapshots(ctx, precis.ID); err != nil {
			return store.PostDraftDone{}, err
		}
	} else {
		reads, err := r.read(ctx, entry.ID)
		if err != nil {
			return store.PostDraftDone{}, err
		}
		for _, read := range reads {
			pages = append(pages, read.Snapshot)
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Entry: %s\n", entry.Title)
	if entry.Year != 0 {
		fmt.Fprintf(&b, "Year: %d\n", entry.Year)
	}
	fmt.Fprintf(&b, "Type: %s\n", orUnknown(entry.Type))
	fmt.Fprintf(&b, "\nCurrent post:\n%s\n", orNone(truncate(entry.Post, maxPostInPrompt)))
	fmt.Fprintf(&b, "\nInstruction: %s\n", orNone(d.Instruction))
	precisText := "none"
	if precis != nil {
		precisText = truncate(precis.Precis, maxPrecisInPrompt)
	}
	fmt.Fprintf(&b, "\nPrécis (its [n] are the page numbers below):\n%s\n", precisText)
	share := r.drafter.ResearchChars() / len(pages)
	allowed := map[string]bool{}
	for i, page := range pages {
		allowed[page.URL] = true
		allowed[page.FinalURL] = true
		fmt.Fprintf(&b, "\nPage %d\nURL: %s\nTitle: %s\nText:\n%s\n", i+1, page.URL, page.Title, truncate(page.Text, share))
	}

	content, err := r.drafter.Ask(ctx, fmt.Sprintf(postPrompt, r.scope), b.String(), store.PurposePost, "post "+entry.Title)
	if err != nil {
		return store.PostDraftDone{}, err
	}
	var a struct {
		Post string `json:"post"`
	}
	if err := json.Unmarshal([]byte(content), &a); err != nil {
		return store.PostDraftDone{}, fmt.Errorf("the model's answer is not the JSON asked for: %w", err)
	}
	post := unlinkUnknown(truncate(strings.TrimSpace(a.Post), 6000), allowed)
	if post == "" {
		return store.PostDraftDone{}, errors.New("the model wrote no post")
	}
	done := store.PostDraftDone{BasePost: entry.Post, Post: post, Model: r.drafter.Model(), PromptVersion: PostPromptVersion}
	if precis != nil {
		done.ResearchID = precis.ID
	}
	return done, nil
}

// markdownLink is a Markdown link, [text](address).
var markdownLink = regexp.MustCompile(`\[([^\]]*)\]\(([^)\s]*)\)`)

// unlinkUnknown keeps only links to the pages the post was drafted from: a
// claim must link to its source, and an address a model made up is no
// source.
func unlinkUnknown(post string, allowed map[string]bool) string {
	return markdownLink.ReplaceAllStringFunc(post, func(m string) string {
		parts := markdownLink.FindStringSubmatch(m)
		if allowed[parts[2]] {
			return m
		}
		return parts[1]
	})
}

func orNone(s string) string {
	if strings.TrimSpace(s) == "" {
		return "none"
	}
	return s
}
