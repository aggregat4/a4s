// Package draft asks a model to turn a page into a link proposal: which
// catalog entry the page is about, and a short annotation backed by the
// page. Every call is paid for out of the portal's budget.
package draft

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/config"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/fetch"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
)

// PromptVersion names the prompt below. Change it with the prompt, so that
// every draft records what it was made with.
const PromptVersion = "link-v3"

// Budget reserves and settles paid calls; the store is one.
type Budget interface {
	Reserve(ctx context.Context, purpose string, amount int64, limits []store.Limit, detail string) (int64, error)
	Settle(ctx context.Context, id, cost int64) error
}

// Drafter drafts proposals with one model.
type Drafter struct {
	model  config.Model
	apiKey string
	scope  string
	limit  int64 // the monthly budget, in millionths
	// monitoring bounds the drafts of what the portal found itself, and
	// curation research and posts.
	monitoring int64
	curation   int64
	budget     Budget
	client     *http.Client
	sleep      func(context.Context, time.Duration) error
}

// New returns a Drafter for a portal's model and budget.
func New(portal config.Portal, apiKey string, budget Budget) (*Drafter, error) {
	if portal.Model == nil {
		return nil, errors.New("draft: the portal has no model")
	}
	if apiKey == "" {
		return nil, errors.New("draft: the model needs an API key")
	}
	return &Drafter{
		model:      *portal.Model,
		apiKey:     apiKey,
		scope:      portal.Scope,
		limit:      int64(math.Round(portal.Budget.Monthly * 1e6)),
		monitoring: int64(math.Round(portal.Budget.Monitoring * 1e6)),
		curation:   int64(math.Round(portal.Budget.Curation * 1e6)),
		budget:     budget,
		client:     &http.Client{Timeout: time.Duration(portal.Model.TimeoutSeconds) * time.Second},
		sleep:      sleep,
	}, nil
}

// Draft is a model's proposal for a page.
type Draft struct {
	EntryID int64 // 0 when the page matches no entry
	// NewEntry is the work the page is about when it is on topic but no
	// entry fits; nil otherwise.
	NewEntry   *NewEntry
	Confidence string
	Title      string
	Annotation string
	Excerpt    string
	Reason     string
	Model      string
	Prompt     string
}

// NewEntry is a work a model found that the catalog lacks.
type NewEntry struct {
	Title   string   `json:"title"`
	Year    yearish  `json:"year"`
	Type    string   `json:"type"`
	Aliases []string `json:"aliases"`
}

// yearish is a year as a model writes it: a number, a number in a string,
// or null for unknown.
type yearish int

func (y *yearish) UnmarshalJSON(data []byte) error {
	var id entryID
	if err := id.UnmarshalJSON(data); err != nil {
		*y = 0 // a year it could not give is an unknown year
		return nil
	}
	*y = yearish(id)
	return nil
}

// entryID is the entry a model names: a JSON number as the prompt asks,
// but also a number written as a string, as DeepSeek V4.1 Flash does. Zero
// means none: null, an empty string or "null".
type entryID int64

func (id *entryID) UnmarshalJSON(data []byte) error {
	raw := strings.TrimSpace(string(data))
	if unquoted, err := strconv.Unquote(raw); err == nil {
		raw = strings.TrimSpace(unquoted)
	}
	if raw == "" || raw == "null" {
		*id = 0
		return nil
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return fmt.Errorf("entry_id %s is not a number", data)
	}
	*id = entryID(n)
	return nil
}

// The model's answer, as the prompt asks for it.
type answer struct {
	EntryID    entryID   `json:"entry_id"`
	Confidence string    `json:"confidence"`
	Title      string    `json:"title"`
	Annotation string    `json:"annotation"`
	Excerpt    string    `json:"excerpt"`
	Reason     string    `json:"reason"`
	NewEntry   *NewEntry `json:"new_entry"`
}

const systemPrompt = `You help curate a small, hand-edited index of links about one topic: %s

You are given the index's catalog of entries and one web page. Decide which entry the page is mainly about, and draft what the index would say about the link.

Rules:
- Use only what the page says. Do not add facts from elsewhere.
- Write in English, even when the page is in another language.
- "annotation": one or two sentences, at most 300 characters, telling a reader what the page offers and why it is worth opening. No praise words, no "This article".
- "excerpt": a short passage copied exactly from the page, in its own language, that supports the match and the annotation. At most 300 characters.
- "title": the page's title, cleaned of site names, in the page's language.
- "entry_id": the id of the matching entry as a JSON number, such as 3, or null when no entry fits or the page is not about the topic. An entry fits when the page is mainly about that work, under its title or any of its other names.
- "new_entry": when the page is mainly about one work within the topic that no entry fits, that work as {"title": its usual English name, "year": the year it was completed or first shown as a JSON number or null, "type": such as building, museum or exhibition, "aliases": its other names, including its name in the page's language}. Otherwise null. Never both an entry_id and a new_entry.
- "confidence": "high" when the page is clearly about that entry, "medium" when it is likely, "low" otherwise.
- "reason": one sentence on why you chose the entry, and what is uncertain.

Answer with a single JSON object with exactly these keys: entry_id, new_entry, confidence, title, annotation, excerpt, reason.`

// Draft asks the model about a page a curator submitted, given the catalog.
func (d *Drafter) Draft(ctx context.Context, page fetch.Page, catalog []store.Entry) (Draft, error) {
	return d.draft(ctx, page, catalog, store.PurposeDraft)
}

// DraftFound asks the model about a page the portal found itself, by
// searching or in a feed. It is paid within the monitoring limit.
func (d *Drafter) DraftFound(ctx context.Context, page fetch.Page, catalog []store.Entry) (Draft, error) {
	return d.draft(ctx, page, catalog, store.PurposeFoundDraft)
}

func (d *Drafter) draft(ctx context.Context, page fetch.Page, catalog []store.Entry, purpose string) (Draft, error) {
	text := truncate(page.Text, d.model.MaxSourceChars)
	var user strings.Builder
	user.WriteString("Catalog (id: title, other names, year, type):\n")
	for _, e := range catalog {
		fmt.Fprintf(&user, "%d: %s", e.ID, e.Title)
		if len(e.Aliases) > 0 {
			fmt.Fprintf(&user, " (also %s)", strings.Join(e.Aliases, "; "))
		}
		if e.Year != 0 {
			fmt.Fprintf(&user, ", %d", e.Year)
		}
		if e.Type != "" {
			fmt.Fprintf(&user, ", %s", e.Type)
		}
		user.WriteString("\n")
	}
	fmt.Fprintf(&user, "\nPage URL: %s\nPage title: %s\nPage text:\n%s\n", page.FinalURL, page.Title, text)

	request := chatRequest{
		Model: d.model.Name,
		Messages: []message{
			{Role: "system", Content: fmt.Sprintf(systemPrompt, d.scope)},
			{Role: "user", Content: user.String()},
		},
		MaxTokens:      d.model.MaxOutputTokens,
		Temperature:    0.2,
		ResponseFormat: &responseFormat{Type: "json_object"},
	}
	content, err := d.complete(ctx, request, purpose, page.FinalURL)
	if err != nil {
		return Draft{}, err
	}
	var a answer
	if err := json.Unmarshal([]byte(stripFence(content)), &a); err != nil {
		return Draft{}, fmt.Errorf("the model's answer is not the JSON asked for: %w", err)
	}
	return d.check(a, page, catalog), nil
}

// check keeps what the model said within what the curator can trust, and
// says where it falls short.
func (d *Drafter) check(a answer, page fetch.Page, catalog []store.Entry) Draft {
	draft := Draft{
		Confidence: a.Confidence,
		Title:      truncate(strings.TrimSpace(a.Title), 300),
		Annotation: truncate(strings.TrimSpace(a.Annotation), 2000),
		Excerpt:    truncate(strings.TrimSpace(a.Excerpt), 4000),
		Reason:     truncate(strings.TrimSpace(a.Reason), 2000),
		Model:      d.model.Name,
		Prompt:     PromptVersion,
	}
	var doubts []string
	switch draft.Confidence {
	case "high", "medium", "low":
	default:
		draft.Confidence = "low"
		doubts = append(doubts, "The model gave no usable confidence.")
	}
	if a.EntryID != 0 {
		for _, e := range catalog {
			if e.ID == int64(a.EntryID) {
				draft.EntryID = e.ID
			}
		}
		if draft.EntryID == 0 {
			doubts = append(doubts, "The model named an entry that does not exist.")
			draft.Confidence = "low"
		}
	}
	if draft.EntryID == 0 && a.NewEntry != nil {
		n := *a.NewEntry
		n.Title = truncate(strings.TrimSpace(n.Title), 300)
		if n.Title != "" {
			if n.Year < 0 || n.Year > 3000 {
				n.Year = 0
			}
			n.Type = truncate(strings.TrimSpace(n.Type), 100)
			draft.NewEntry = &n
		}
	}
	if draft.Excerpt != "" && !strings.Contains(squash(page.Text), squash(draft.Excerpt)) {
		doubts = append(doubts, "The excerpt is not in the page as read.")
		draft.Confidence = "low"
	}
	if page.Truncated {
		doubts = append(doubts, "Only the start of a long page was read.")
	}
	if len(doubts) > 0 {
		draft.Reason = strings.TrimSpace(draft.Reason + " " + strings.Join(doubts, " "))
	}
	return draft
}

type chatRequest struct {
	Model          string          `json:"model"`
	Messages       []message       `json:"messages"`
	MaxTokens      int             `json:"max_tokens"`
	Temperature    float64         `json:"temperature"`
	ResponseFormat *responseFormat `json:"response_format,omitempty"`
	// imageBytes is how much of the request is an image, which is paid by
	// its size in pixels rather than in bytes.
	imageBytes int
}

type message struct {
	Role    string `json:"role"`
	Content any    `json:"content"` // a string, or []part
}

// part is a part of a message that has an image.
type part struct {
	Type     string    `json:"type"`
	Text     string    `json:"text,omitempty"`
	ImageURL *imageURL `json:"image_url,omitempty"`
}

type imageURL struct {
	URL string `json:"url"`
}

// maxImageTokens bounds what an image counts for. Models scale larger ones
// down to about this many; a small copy of an image takes far fewer.
const maxImageTokens = 4096

type responseFormat struct {
	Type string `json:"type"`
}

type chatResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     int64 `json:"prompt_tokens"`
		CompletionTokens int64 `json:"completion_tokens"`
	} `json:"usage"`
}

// errRetry marks a failure worth trying again: the API was busy or failed.
type errRetry struct{ error }

// complete sends a chat request, trying again when the API is busy, and
// pays for every attempt out of the budget.
func (d *Drafter) complete(ctx context.Context, request chatRequest, purpose, about string) (string, error) {
	body, err := json.Marshal(request)
	if err != nil {
		return "", err
	}
	// A token is at least one byte, so the request's length in bytes
	// bounds its tokens.
	tokens := len(body) - request.imageBytes
	if request.imageBytes > 0 {
		tokens += maxImageTokens
	}
	maxCost := cost(int64(tokens), d.model.InputPrice) + cost(int64(request.MaxTokens), d.model.OutputPrice)
	var last error
	for attempt := 1; attempt <= d.model.Attempts; attempt++ {
		if attempt > 1 {
			if err := d.sleep(ctx, time.Duration(attempt-1)*2*time.Second); err != nil {
				return "", err
			}
		}
		content, err := d.attempt(ctx, body, maxCost, purpose, about)
		var retry errRetry
		if err == nil || !errors.As(err, &retry) {
			return content, err
		}
		last = retry.error
	}
	return "", fmt.Errorf("the model failed %d times: %w", d.model.Attempts, last)
}

func (d *Drafter) attempt(ctx context.Context, body []byte, maxCost int64, purpose, about string) (string, error) {
	limits := []store.Limit{{Amount: d.limit}}
	switch purpose {
	case store.PurposeFoundDraft:
		limits = append(limits, store.Limit{Purposes: store.MonitoringPurposes, Amount: d.monitoring})
	case store.PurposeResearch, store.PurposePost, store.PurposeAnnotation, store.PurposeDescription:
		limits = append(limits, store.Limit{Purposes: store.CurationPurposes, Amount: d.curation})
	}
	reservation, err := d.budget.Reserve(ctx, purpose, maxCost, limits, d.model.Name+" "+about)
	if err != nil {
		return "", err
	}
	// Until the API says otherwise, the call may have cost all it could.
	spent := maxCost
	defer func() {
		// Record the cost even when the request was cancelled.
		_ = d.budget.Settle(context.WithoutCancel(ctx), reservation, spent)
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(d.model.BaseURL, "/")+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+d.apiKey)
	res, err := d.client.Do(req)
	if err != nil {
		return "", errRetry{fmt.Errorf("calling the model: %w", err)}
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return "", errRetry{fmt.Errorf("reading the model's answer: %w", err)}
	}
	if res.StatusCode != http.StatusOK {
		failure := fmt.Errorf("the model API answered %s: %s", res.Status, truncate(strings.TrimSpace(string(data)), 300))
		if res.StatusCode < 500 {
			// The API refused the request without running it. A server
			// error may come after the model ran, so it keeps its
			// reservation.
			spent = 0
		}
		if res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= 500 {
			return "", errRetry{failure}
		}
		return "", failure
	}
	var answer chatResponse
	if err := json.Unmarshal(data, &answer); err != nil {
		return "", fmt.Errorf("the model API's answer is not JSON: %w", err)
	}
	if answer.Usage != nil {
		spent = cost(answer.Usage.PromptTokens, d.model.InputPrice) + cost(answer.Usage.CompletionTokens, d.model.OutputPrice)
	}
	if len(answer.Choices) == 0 {
		return "", errors.New("the model API's answer has no choices")
	}
	return answer.Choices[0].Message.Content, nil
}

// Ask sends one long request, such as research, within the curation
// limit, and returns the model's JSON answer. It is paid for as purpose.
func (d *Drafter) Ask(ctx context.Context, system, user, purpose, about string) (string, error) {
	request := chatRequest{
		Model:          d.model.Name,
		Messages:       []message{{Role: "system", Content: system}, {Role: "user", Content: user}},
		MaxTokens:      d.model.ResearchOutputTokens,
		Temperature:    0.2,
		ResponseFormat: &responseFormat{Type: "json_object"},
	}
	content, err := d.complete(ctx, request, purpose, about)
	return stripFence(content), err
}

// AskBrief sends one short request about one page, such as redrafting an
// annotation, within the curation limit, and returns the model's JSON
// answer. Its answer is bounded as drafting's is.
func (d *Drafter) AskBrief(ctx context.Context, system, user, purpose, about string) (string, error) {
	request := chatRequest{
		Model:          d.model.Name,
		Messages:       []message{{Role: "system", Content: system}, {Role: "user", Content: user}},
		MaxTokens:      d.model.MaxOutputTokens,
		Temperature:    0.2,
		ResponseFormat: &responseFormat{Type: "json_object"},
	}
	content, err := d.complete(ctx, request, purpose, about)
	return stripFence(content), err
}

// ReadsImages tells whether the model takes images.
func (d *Drafter) ReadsImages() bool { return d.model.ReadsImages }

// AskAboutImage is AskBrief about an image instead of a page.
func (d *Drafter) AskAboutImage(ctx context.Context, system, user, mediaType string, image []byte, purpose, about string) (string, error) {
	address := "data:" + mediaType + ";base64," + base64.StdEncoding.EncodeToString(image)
	request := chatRequest{
		Model: d.model.Name,
		Messages: []message{{Role: "system", Content: system}, {Role: "user", Content: []part{
			{Type: "text", Text: user}, {Type: "image_url", ImageURL: &imageURL{URL: address}},
		}}},
		MaxTokens:      d.model.MaxOutputTokens,
		Temperature:    0.2,
		ResponseFormat: &responseFormat{Type: "json_object"},
		imageBytes:     len(address),
	}
	content, err := d.complete(ctx, request, purpose, about)
	return stripFence(content), err
}

// SourceChars is how much of one page a request may send.
func (d *Drafter) SourceChars() int { return d.model.MaxSourceChars }

// MaxBriefCost is the most one try of a short request can cost: a request
// of at most prompt characters besides the page's text, and the longest
// answer, estimated as MaxAskCost is.
func (d *Drafter) MaxBriefCost(prompt int) int64 {
	return cost(int64(prompt+d.model.MaxSourceChars), d.model.InputPrice) +
		cost(int64(d.model.MaxOutputTokens), d.model.OutputPrice)
}

// Model is the name of the model the drafter asks.
func (d *Drafter) Model() string { return d.model.Name }

// ResearchChars is how much page text a long request may send in all.
func (d *Drafter) ResearchChars() int { return d.model.ResearchChars }

// MaxAskCost is the most one try of a long request can cost: a request of
// at most prompt characters besides the pages' text, and the longest
// answer. Characters can take several bytes, but a token is at least one
// byte and rarely more than one character, so it is an estimate.
func (d *Drafter) MaxAskCost(prompt int) int64 {
	return cost(int64(prompt+d.model.ResearchChars), d.model.InputPrice) +
		cost(int64(d.model.ResearchOutputTokens), d.model.OutputPrice)
}

// cost is what tokens cost at a price per million tokens, in millionths
// of the currency: the price itself per token. It rounds up.
func cost(tokens int64, pricePerMillion float64) int64 {
	return int64(math.Ceil(float64(tokens) * pricePerMillion))
}

// FormatMoney shows millionths of a currency as an amount, such as
// "USD 0.0123".
func FormatMoney(millionths int64, currency string) string {
	return currency + " " + strconv.FormatFloat(float64(millionths)/1e6, 'f', 4, 64)
}

// stripFence removes a Markdown code fence some models put around JSON.
func stripFence(s string) string {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "```") {
		return s
	}
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```")
	return strings.TrimSpace(strings.TrimSuffix(s, "```"))
}

func truncate(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}

// squash makes text comparable across whitespace differences.
func squash(s string) string { return strings.Join(strings.Fields(s), " ") }

func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
