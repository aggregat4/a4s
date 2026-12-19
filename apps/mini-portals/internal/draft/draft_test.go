package draft

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/config"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/fetch"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
)

var testNow = time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)

// fakeModel is an OpenAI-compatible chat API that answers from a script.
type fakeModel struct {
	mu       sync.Mutex
	answers  []func(w http.ResponseWriter)
	requests []map[string]any
	auth     []string
}

func (m *fakeModel) start(t *testing.T) string {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		require.Equal(t, "/v1/chat/completions", r.URL.Path)
		var body map[string]any
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		m.requests = append(m.requests, body)
		m.auth = append(m.auth, r.Header.Get("Authorization"))
		require.NotEmpty(t, m.answers, "the model was called more often than expected")
		answer := m.answers[0]
		m.answers = m.answers[1:]
		answer(w)
	}))
	t.Cleanup(server.Close)
	return server.URL + "/v1"
}

func reply(content string, promptTokens, completionTokens int) func(w http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": content}}},
			"usage":   map[string]any{"prompt_tokens": promptTokens, "completion_tokens": completionTokens},
		})
	}
}

func status(code int) func(w http.ResponseWriter) {
	return func(w http.ResponseWriter) { http.Error(w, `{"message":"busy"}`, code) }
}

func setup(t *testing.T, baseURL string, monthly float64) (*Drafter, *store.Store) {
	t.Helper()
	db, err := store.Open(":memory:", func() time.Time { return testNow })
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	portal, err := config.Parse([]byte(`{
		"title": "Tadao Ando",
		"scope": "The work of the architect Tadao Ando",
		"model": {"base_url": "` + baseURL + `", "name": "deepseek-v4-1-flash-1017", "input_price": 0.5, "output_price": 2},
		"budget": {"monthly": ` + jsonNumber(monthly) + `}
	}`))
	require.NoError(t, err)
	d, err := New(portal, "test-key", db)
	require.NoError(t, err)
	d.sleep = func(context.Context, time.Duration) error { return nil }
	return d, db
}

func jsonNumber(f float64) string {
	b, _ := json.Marshal(f)
	return string(b)
}

var page = fetch.Page{
	URL:      "https://example.org/church",
	FinalURL: "https://example.org/church",
	Title:    "Church of the Light | Architecture Daily",
	Text:     "The chapel in Ibaraki, Osaka, was completed in 1989.\n\nA cross is cut into the concrete wall behind the altar, and daylight enters through it.",
}

var catalog = []store.Entry{
	{ID: 1, Title: "Church of the Light", Year: 1989, Type: "building"},
	{ID: 2, Title: "Azuma House", Year: 1976, Type: "building"},
}

const goodAnswer = `{"entry_id": 1, "confidence": "high", "title": "Church of the Light",
	"annotation": "A short account of how daylight enters the chapel through the cross cut into its wall.",
	"excerpt": "A cross is cut into the concrete wall behind the altar",
	"reason": "The page names the chapel in Ibaraki."}`

func TestDraftMatchesTheEntryAndPaysWhatTheAPIReports(t *testing.T) {
	model := &fakeModel{answers: []func(http.ResponseWriter){reply("```json\n"+goodAnswer+"\n```", 1000, 100)}}
	d, db := setup(t, model.start(t), 1)

	draft, err := d.Draft(context.Background(), page, catalog)
	require.NoError(t, err)
	assert.Equal(t, int64(1), draft.EntryID)
	assert.Equal(t, "high", draft.Confidence)
	assert.Equal(t, "Church of the Light", draft.Title)
	assert.Equal(t, "A cross is cut into the concrete wall behind the altar", draft.Excerpt)
	assert.Equal(t, "deepseek-v4-1-flash-1017", draft.Model)
	assert.Equal(t, PromptVersion, draft.Prompt)

	require.Len(t, model.requests, 1)
	assert.Equal(t, "Bearer test-key", model.auth[0])
	assert.Equal(t, "deepseek-v4-1-flash-1017", model.requests[0]["model"])
	assert.EqualValues(t, 800, model.requests[0]["max_tokens"])
	messages := model.requests[0]["messages"].([]any)
	assert.Contains(t, messages[0].(map[string]any)["content"], "The work of the architect Tadao Ando")
	assert.Contains(t, messages[1].(map[string]any)["content"], "1: Church of the Light, 1989, building")
	assert.Contains(t, messages[1].(map[string]any)["content"], "daylight enters through it")

	// 1000 tokens at 0.5 and 100 at 2 per million: 700 millionths.
	spent, err := db.MonthSpent(context.Background())
	require.NoError(t, err)
	assert.Equal(t, int64(700), spent)
}

func TestDraftDoubtsWhatThePageDoesNotSay(t *testing.T) {
	answer := `{"entry_id": 7, "confidence": "certain", "title": "Church of the Light",
		"annotation": "About the chapel.", "excerpt": "Ando designed it in a single night.", "reason": "It is the chapel."}`
	model := &fakeModel{answers: []func(http.ResponseWriter){reply(answer, 10, 10)}}
	d, _ := setup(t, model.start(t), 1)
	draft, err := d.Draft(context.Background(), page, catalog)
	require.NoError(t, err)
	assert.Zero(t, draft.EntryID)
	assert.Equal(t, "low", draft.Confidence)
	assert.Contains(t, draft.Reason, "no usable confidence")
	assert.Contains(t, draft.Reason, "an entry that does not exist")
	assert.Contains(t, draft.Reason, "The excerpt is not in the page as read")
}

func TestDraftStopsAtTheBudget(t *testing.T) {
	model := &fakeModel{}
	// The request and its longest answer may cost more than a budget of
	// 0.001 (1000 millionths): 800 answer tokens alone cost 1600.
	d, db := setup(t, model.start(t), 0.001)
	_, err := d.Draft(context.Background(), page, catalog)
	require.ErrorIs(t, err, store.ErrOverBudget)
	assert.Empty(t, model.requests)
	spent, err := db.MonthSpent(context.Background())
	require.NoError(t, err)
	assert.Zero(t, spent)
}

func TestDraftTriesAgainWhenTheAPIIsBusy(t *testing.T) {
	model := &fakeModel{answers: []func(http.ResponseWriter){
		status(http.StatusTooManyRequests),
		status(http.StatusBadGateway),
		reply(goodAnswer, 1000, 100),
	}}
	d, db := setup(t, model.start(t), 1)
	draft, err := d.Draft(context.Background(), page, catalog)
	require.NoError(t, err)
	assert.Equal(t, int64(1), draft.EntryID)
	assert.Len(t, model.requests, 3)

	// The refused request cost nothing; the failed one may have run, so
	// it counts at what it reserved.
	spent, err := db.MonthSpent(context.Background())
	require.NoError(t, err)
	assert.Greater(t, spent, int64(700))
}

func TestDraftGivesUpAfterItsAttempts(t *testing.T) {
	model := &fakeModel{answers: []func(http.ResponseWriter){
		status(http.StatusServiceUnavailable), status(http.StatusServiceUnavailable), status(http.StatusServiceUnavailable),
	}}
	d, _ := setup(t, model.start(t), 1)
	_, err := d.Draft(context.Background(), page, catalog)
	require.ErrorContains(t, err, "failed 3 times")
}

func TestDraftDoesNotRetryARefusal(t *testing.T) {
	model := &fakeModel{answers: []func(http.ResponseWriter){status(http.StatusUnauthorized)}}
	d, db := setup(t, model.start(t), 1)
	_, err := d.Draft(context.Background(), page, catalog)
	require.ErrorContains(t, err, "401")
	spent, err := db.MonthSpent(context.Background())
	require.NoError(t, err)
	assert.Zero(t, spent)
}

func TestFormatMoney(t *testing.T) {
	assert.Equal(t, "USD 0.0007", FormatMoney(700, "USD"))
	assert.Equal(t, "EUR 5.0000", FormatMoney(5_000_000, "EUR"))
}

// DeepSeek V4.1 Flash on Mistral writes the entry's id as a string.
func TestDraftReadsAnEntryIDWrittenAsAString(t *testing.T) {
	for answer, want := range map[string]int64{
		`{"entry_id": "1", "confidence": "high", "title": "Church of the Light", "annotation": "About the chapel.", "excerpt": "", "reason": "It is the chapel."}`: 1,
		`{"entry_id": "", "confidence": "low", "title": "Villa Savoye", "annotation": "Not Ando.", "excerpt": "", "reason": "Not about Ando."}`:                    0,
		`{"entry_id": "null", "confidence": "low", "title": "Villa Savoye", "annotation": "Not Ando.", "excerpt": "", "reason": "Not about Ando."}`:                0,
		`{"entry_id": null, "confidence": "low", "title": "Villa Savoye", "annotation": "Not Ando.", "excerpt": "", "reason": "Not about Ando."}`:                  0,
		`{"entry_id": 2, "confidence": "high", "title": "Azuma House", "annotation": "About the house.", "excerpt": "", "reason": "It is the house."}`:             2,
	} {
		model := &fakeModel{answers: []func(http.ResponseWriter){reply(answer, 10, 10)}}
		d, _ := setup(t, model.start(t), 1)
		draft, err := d.Draft(context.Background(), page, catalog)
		require.NoError(t, err, answer)
		assert.Equal(t, want, draft.EntryID, answer)
	}
}

func TestDraftProposesAWorkTheCatalogLacks(t *testing.T) {
	answer := `{"entry_id": null, "new_entry": {"title": "Water Temple", "year": "1991", "type": "temple", "aliases": ["本福寺水御堂"]},
		"confidence": "medium", "title": "Water Temple", "annotation": "About the temple.", "excerpt": "", "reason": "Not in the catalog."}`
	model := &fakeModel{answers: []func(http.ResponseWriter){reply(answer, 10, 10)}}
	d, _ := setup(t, model.start(t), 1)
	draft, err := d.Draft(context.Background(), page, catalog)
	require.NoError(t, err)
	require.NotNil(t, draft.NewEntry)
	assert.Equal(t, "Water Temple", draft.NewEntry.Title)
	assert.Equal(t, 1991, int(draft.NewEntry.Year))
	assert.Equal(t, []string{"本福寺水御堂"}, draft.NewEntry.Aliases)
	assert.Contains(t, model.requests[0]["messages"].([]any)[0].(map[string]any)["content"], `"new_entry"`)

	// An entry that fits wins over a new one.
	both := `{"entry_id": 1, "new_entry": {"title": "Church of the Light", "year": 1989}, "confidence": "high",
		"title": "Church", "annotation": "", "excerpt": "", "reason": ""}`
	model = &fakeModel{answers: []func(http.ResponseWriter){reply(both, 10, 10)}}
	d, _ = setup(t, model.start(t), 1)
	draft, err = d.Draft(context.Background(), page, catalog)
	require.NoError(t, err)
	assert.Equal(t, int64(1), draft.EntryID)
	assert.Nil(t, draft.NewEntry)
}
