package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/config"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/draft"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/fetch"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/submit"
)

// articleSite is a site with one article and a folder robots may not read.
func articleSite(t *testing.T) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			_, _ = w.Write([]byte("User-agent: *\nDisallow: /private/\n"))
		case "/church":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<!doctype html><html><head><title>Church of the Light | Architecture Daily</title></head><body><article>
<p>The chapel in Ibaraki, Osaka, was completed in 1989. A cross is cut into the concrete wall behind the altar, and daylight enters through it.</p>
<p>The building is a simple concrete box, crossed by a freestanding wall at fifteen degrees. Visitors enter between the two walls before they turn into the chapel.</p>
</article></body></html>`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server.URL
}

// modelAPI answers every chat request with the same draft, for 1000 input
// and 100 output tokens.
func modelAPI(t *testing.T, entryID int64) (string, *int) {
	t.Helper()
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		content, err := json.Marshal(map[string]any{
			"entry_id":   entryID,
			"confidence": "high",
			"title":      "Church of the Light",
			"annotation": "How daylight enters the chapel through the cross cut into its wall.",
			"excerpt":    "A cross is cut into the concrete wall behind the altar",
			"reason":     "The page names the chapel in Ibaraki.",
		})
		require.NoError(t, err)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": string(content)}}},
			"usage":   map[string]any{"prompt_tokens": 1000, "completion_tokens": 100},
		})
	}))
	t.Cleanup(server.Close)
	return server.URL, &calls
}

// drafting runs a dev portal that drafts with a model, and the worker that
// a test drives one submission at a time.
func drafting(t *testing.T, modelURL string) (*testPortal, *submit.Worker) {
	t.Helper()
	db := openStore(t)
	portal, err := config.Parse([]byte(`{"title": "Tadao Ando", "scope": "The work of Tadao Ando",
		"model": {"base_url": "` + modelURL + `", "name": "deepseek-v4-1-flash-1017", "input_price": 0.5, "output_price": 2},
		"budget": {"currency": "USD", "monthly": 1}}`))
	require.NoError(t, err)
	drafter, err := draft.New(portal, "test-key", db)
	require.NoError(t, err)
	worker := &submit.Worker{
		Store: db,
		Fetcher: fetch.New(fetch.Options{
			UserAgent: "MiniPortals/1 (test)", MaxBytes: 1 << 20, Timeout: 5 * time.Second, AllowPrivate: true,
			Now: func() time.Time { return testNow },
		}),
		Drafter: drafter,
	}
	p := newPortal(t, db, Config{DevUser: "curator", Drafting: true, Currency: "USD", MonthlyBudget: 1_000_000})
	return p, worker
}

func work(t *testing.T, worker *submit.Worker) {
	t.Helper()
	worked, err := worker.ProcessNext(context.Background())
	require.NoError(t, err)
	require.True(t, worked)
}

func TestCuratorSubmitsAPageThatAModelDrafts(t *testing.T) {
	site := articleSite(t)
	models, calls := modelAPI(t, 1)
	p, worker := drafting(t, models)
	church := p.createEntry("Church of the Light", 1989)
	require.Equal(t, int64(1), church)

	// The bookmarklet opens the submit form with the page's address.
	page := p.get("/curate/submit?url=" + url.QueryEscape(site+"/church"))
	assert.Equal(t, http.StatusOK, page.status)
	assert.Contains(t, page.body, `value="`+site+`/church"`)
	assert.Contains(t, page.body, `href="javascript:location.href=`)

	// Tracking parameters and the fragment are dropped.
	res := p.post("/curate/submissions", url.Values{"url": {site + "/church?utm_source=feed#top"}})
	require.Equal(t, http.StatusSeeOther, res.status)
	inbox := p.get("/curate")
	assert.Contains(t, inbox.body, "Waiting to be read.")
	assert.Contains(t, inbox.body, site+"/church<")

	// The same page cannot be submitted twice.
	again := p.post("/curate/submissions", url.Values{"url": {site + "/church"}})
	assert.Equal(t, http.StatusBadRequest, again.status)
	assert.Contains(t, again.body, "already reviewed, or waits for review")

	work(t, worker)
	assert.Equal(t, 1, *calls)
	inbox = p.get("/curate")
	assert.NotContains(t, inbox.body, "Waiting to be read.")
	assert.Contains(t, inbox.body, "Drafted by deepseek-v4-1-flash-1017 ("+draft.PromptVersion+")")
	assert.Contains(t, inbox.body, "Confidence: high.")
	assert.Contains(t, inbox.body, "The page names the chapel in Ibaraki.")
	assert.Contains(t, inbox.body, "How daylight enters the chapel")
	assert.Contains(t, inbox.body, "Spent this month: USD 0.0007 of USD 1.0000.")

	proposals, err := p.store.PendingProposals(context.Background())
	require.NoError(t, err)
	require.Len(t, proposals, 1)
	proposal := proposals[0]
	assert.Equal(t, church, proposal.EntryID)
	assert.NotZero(t, proposal.SnapshotID)
	assert.Equal(t, "model", proposal.MadeBy)

	res = p.post("/curate/proposals/"+strconv.FormatInt(proposal.ID, 10)+"/approve", url.Values{
		"entry": {strconv.FormatInt(church, 10)}, "url": {proposal.URL}, "title": {proposal.Title}, "annotation": {proposal.Annotation},
	})
	require.Equal(t, http.StatusSeeOther, res.status)
	public := p.follow("/works/1")
	assert.Contains(t, public.body, `href="`+site+`/church"`)
	assert.Contains(t, public.body, "How daylight enters the chapel through the cross cut into its wall.")

	// Once reviewed, the page cannot be submitted again.
	again = p.post("/curate/submissions", url.Values{"url": {site + "/church"}})
	assert.Equal(t, http.StatusBadRequest, again.status)
}

func TestFailedSubmissionsCanBeRetriedOrDismissed(t *testing.T) {
	site := articleSite(t)
	models, calls := modelAPI(t, 1)
	p, worker := drafting(t, models)

	require.Equal(t, http.StatusSeeOther, p.post("/curate/submissions", url.Values{"url": {site + "/private/notes"}}).status)
	work(t, worker)
	assert.Zero(t, *calls)
	inbox := p.get("/curate")
	assert.Contains(t, inbox.body, "robots.txt asks robots not to read this page")

	subs, err := p.store.OpenSubmissions(context.Background())
	require.NoError(t, err)
	require.Len(t, subs, 1)
	id := strconv.FormatInt(subs[0].ID, 10)

	// Retrying queues it again; it fails again for the same reason.
	require.Equal(t, http.StatusSeeOther, p.post("/curate/submissions/"+id+"/retry", nil).status)
	assert.Contains(t, p.get("/curate").body, "Waiting to be read.")
	work(t, worker)

	require.Equal(t, http.StatusSeeOther, p.post("/curate/submissions/"+id+"/dismiss", nil).status)
	inbox = p.get("/curate")
	assert.NotContains(t, inbox.body, "robots.txt")
	assert.Equal(t, http.StatusBadRequest, p.post("/curate/submissions/"+id+"/dismiss", nil).status)

	// A page the curator submitted can be submitted again once dismissed.
	assert.Equal(t, http.StatusSeeOther, p.post("/curate/submissions", url.Values{"url": {site + "/private/notes"}}).status)
}

func TestSubmissionsWaitWhenTheBudgetIsSpent(t *testing.T) {
	site := articleSite(t)
	models, calls := modelAPI(t, 1)
	p, worker := drafting(t, models)
	// Almost all of this month's budget is gone.
	reservation, err := p.store.Reserve(context.Background(), "draft", 999_000, []store.Limit{{Amount: 1_000_000}}, "earlier")
	require.NoError(t, err)
	require.NoError(t, p.store.Settle(context.Background(), reservation, 999_000))

	require.Equal(t, http.StatusSeeOther, p.post("/curate/submissions", url.Values{"url": {site + "/church"}}).status)
	work(t, worker)
	assert.Zero(t, *calls)
	inbox := p.get("/curate")
	assert.Contains(t, inbox.body, "go over this month&#39;s budget")
	assert.Contains(t, inbox.body, "Spent this month: USD 0.9990 of USD 1.0000.")
}

func TestPortalsWithoutAModelProposeThePageAsItIs(t *testing.T) {
	site := articleSite(t)
	db := openStore(t)
	p := newPortal(t, db, Config{DevUser: "curator"})
	worker := &submit.Worker{Store: db, Fetcher: fetch.New(fetch.Options{
		UserAgent: "MiniPortals/1 (test)", MaxBytes: 1 << 20, Timeout: 5 * time.Second, AllowPrivate: true,
	})}
	inbox := p.get("/curate")
	assert.Contains(t, inbox.body, "no model is set up")
	assert.NotContains(t, inbox.body, "Spent this month")

	require.Equal(t, http.StatusSeeOther, p.post("/curate/submissions", url.Values{"url": {site + "/church"}}).status)
	work(t, worker)
	proposals, err := db.PendingProposals(context.Background())
	require.NoError(t, err)
	require.Len(t, proposals, 1)
	assert.Equal(t, "Church of the Light | Architecture Daily", proposals[0].Title)
	assert.Contains(t, proposals[0].Excerpt, "The chapel in Ibaraki")
	assert.Empty(t, proposals[0].Annotation)
	assert.Zero(t, proposals[0].EntryID)
}

func TestInterruptedWorkIsTakenUpAgain(t *testing.T) {
	db := openStore(t)
	ctx := context.Background()
	_, err := db.Submit(ctx, "https://example.org/church")
	require.NoError(t, err)
	_, ok, err := db.ClaimSubmission(ctx)
	require.NoError(t, err)
	require.True(t, ok)
	_, err = db.Reserve(ctx, "draft", 2000, []store.Limit{{Amount: 1_000_000}}, "cut short")
	require.NoError(t, err)
	_, err = db.QueueSearchRun(ctx, store.SearchMonitor, 0)
	require.NoError(t, err)
	_, ok, err = db.ClaimSearchRun(ctx)
	require.NoError(t, err)
	require.True(t, ok)

	// What a restart does before working again.
	require.NoError(t, db.RequeueInterrupted(ctx))
	require.NoError(t, db.SettleInterrupted(ctx))

	subs, err := db.OpenSubmissions(ctx)
	require.NoError(t, err)
	require.Len(t, subs, 1)
	assert.Equal(t, "queued", subs[0].State)
	runs, err := db.SearchRuns(ctx, store.SearchMonitor, 0, 1)
	require.NoError(t, err)
	require.Len(t, runs, 1)
	assert.Equal(t, "queued", runs[0].State)
	spent, err := db.MonthSpent(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(2000), spent)
	_, err = db.Reserve(ctx, "draft", 999_000, []store.Limit{{Amount: 1_000_000}}, "too much")
	require.ErrorIs(t, err, store.ErrOverBudget)
}
