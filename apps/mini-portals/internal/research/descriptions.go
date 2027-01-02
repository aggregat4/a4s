package research

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
)

// DescriptionPromptVersion names the prompt below. Change it with the
// prompt, so that every description records what it was made with.
const DescriptionPromptVersion = "description-v1"

// maxDescription bounds a description, as the curator's form does.
const maxDescription = 300

const descriptionPrompt = `You help curate a small, hand-edited index about one topic: %s

You are given a picture found for one entry of the index. Write its description for people who cannot see it.

Rules:
- Say what the picture shows: the subject, the viewpoint and what stands out, such as materials, light or surroundings. Say so when it is a drawing, a plan, a model or a portrait.
- One sentence in English, at most 150 characters. Do not start with "Image of" or "Photo of".
- Use the entry's name when the picture can show it. When it clearly shows something else, describe that instead, without the name.
- Describe only what can be seen. Do not add facts, and do not name people.
- The source's title for the picture may help, and may be wrong or a mere file name.

Answer with a single JSON object with exactly one key: description.`

// ReadsImages tells whether the model can describe images.
func (r *Researcher) ReadsImages() bool { return r.drafter.ReadsImages() }

// DescribeImage has the model describe a proposed image.
func (r *Researcher) DescribeImage(ctx context.Context, img store.Image) (store.ImageDescription, error) {
	entry, err := r.store.Entry(ctx, img.EntryID)
	if err != nil {
		return store.ImageDescription{}, err
	}
	file, err := r.store.ImageFile(ctx, img.ID, store.SizeSmall)
	if err != nil {
		return store.ImageDescription{}, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Entry: %s\n", entry.Title)
	if len(entry.Aliases) > 0 {
		fmt.Fprintf(&b, "Other names: %s\n", strings.Join(entry.Aliases, "; "))
	}
	fmt.Fprintf(&b, "Type: %s\nThe source's title for the picture: %s\n", orUnknown(entry.Type), orNone(img.Alt))

	content, err := r.drafter.AskAboutImage(ctx, fmt.Sprintf(descriptionPrompt, r.scope), b.String(),
		file.MediaType, file.Data, store.PurposeDescription, fmt.Sprintf("description of image %d", img.ID))
	if err != nil {
		return store.ImageDescription{}, err
	}
	var a struct {
		Description string `json:"description"`
	}
	if err := json.Unmarshal([]byte(content), &a); err != nil {
		return store.ImageDescription{}, fmt.Errorf("the model's answer is not the JSON asked for: %w", err)
	}
	text := truncate(strings.Join(strings.Fields(a.Description), " "), maxDescription)
	if text == "" {
		return store.ImageDescription{}, errors.New("the model wrote no description")
	}
	return store.ImageDescription{Text: text, Model: r.drafter.Model(), PromptVersion: DescriptionPromptVersion}, nil
}
