package research

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
)

// AnnotationPromptVersion names the prompt below. Change it with the
// prompt, so that every redraft records what it was made with.
const AnnotationPromptVersion = "annotation-v1"

// maxAnnotationInPrompt bounds the current annotation in a prompt.
const maxAnnotationInPrompt = 2000

const annotationPrompt = `You help curate a small, hand-edited index of links about one topic: %s

You are given one entry of the index, a link of it with its current annotation (possibly empty), and the linked page as it reads now. Redraft the annotation for the page as it is now.

Rules:
- Use only what the page says. Do not add facts from elsewhere.
- Write in English, even when the page is in another language.
- One or two sentences, at most 300 characters, telling a reader what the page offers and why it is worth opening. No praise words, no "This article".
- Say what the page tells about the work, such as its history, design or photographs of it. Leave out what the site around it offers: navigation, other language versions, how to cite it, comments or related articles.
- Keep the current annotation's wording where the page still supports it; change what the page no longer says, and add what it now offers that matters to the entry.

Answer with a single JSON object with exactly one key: annotation.`

// MaxAnnotationCost is the most one try of redrafting an annotation can
// cost.
func (r *Researcher) MaxAnnotationCost() int64 {
	return r.drafter.MaxBriefCost(len(annotationPrompt) + len(r.scope) + promptAllowance + maxAnnotationInPrompt)
}

// RedraftAnnotation has the model redraft a link's annotation from its
// page, read again, or as read before when it cannot be read now.
func (r *Researcher) RedraftAnnotation(ctx context.Context, d store.AnnotationDraft) (store.AnnotationDraftDone, error) {
	entry, err := r.store.Entry(ctx, d.EntryID)
	if err != nil {
		return store.AnnotationDraftDone{}, err
	}
	if entry.IsDiscarded() {
		return store.AnnotationDraftDone{}, errors.New("the entry was discarded")
	}
	link, err := r.store.LinkPageOf(ctx, d.ResourceID)
	if err != nil {
		return store.AnnotationDraftDone{}, err
	}
	page, err := r.fetcher.Fetch(ctx, link.URL)
	if ctx.Err() != nil {
		return store.AnnotationDraftDone{}, ctx.Err()
	}
	read, ok := readOrKept(link, page, err)
	if !ok {
		return store.AnnotationDraftDone{}, fmt.Errorf("the page could not be read, and none was kept from before: %w", err)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Entry: %s\n", entry.Title)
	if len(entry.Aliases) > 0 {
		fmt.Fprintf(&b, "Other names: %s\n", strings.Join(entry.Aliases, "; "))
	}
	if entry.Year != 0 {
		fmt.Fprintf(&b, "Year: %d\n", entry.Year)
	}
	fmt.Fprintf(&b, "Type: %s\n", orUnknown(entry.Type))
	fmt.Fprintf(&b, "\nLink: %s\nLink title: %s\nCurrent annotation: %s\n",
		link.URL, link.Title, orNone(truncate(link.Annotation, maxAnnotationInPrompt)))
	fmt.Fprintf(&b, "\nPage title: %s\nPage text:\n%s\n", read.Snapshot.Title, truncate(read.Snapshot.Text, r.drafter.SourceChars()))

	content, err := r.drafter.AskBrief(ctx, fmt.Sprintf(annotationPrompt, r.scope), b.String(),
		store.PurposeAnnotation, "annotation "+link.URL)
	if err != nil {
		return store.AnnotationDraftDone{}, err
	}
	var a struct {
		Annotation string `json:"annotation"`
	}
	if err := json.Unmarshal([]byte(content), &a); err != nil {
		return store.AnnotationDraftDone{}, fmt.Errorf("the model's answer is not the JSON asked for: %w", err)
	}
	annotation := truncate(strings.TrimSpace(a.Annotation), 2000)
	if annotation == "" {
		return store.AnnotationDraftDone{}, errors.New("the model wrote no annotation")
	}
	return store.AnnotationDraftDone{
		Page: read, BaseAnnotation: link.Annotation, Annotation: annotation,
		Model: r.drafter.Model(), PromptVersion: AnnotationPromptVersion,
	}, nil
}
