package search

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/config"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
)

// ledger is a budget that records what it was asked.
type ledger struct {
	limits  [][]store.Limit
	settled []int64
	refuse  bool
}

func (l *ledger) Reserve(_ context.Context, _ string, _ int64, limits []store.Limit, _ string) (int64, error) {
	if l.refuse {
		return 0, store.ErrOverBudget
	}
	l.limits = append(l.limits, limits)
	return int64(len(l.limits)), nil
}

func (l *ledger) Settle(_ context.Context, _, cost int64) error {
	l.settled = append(l.settled, cost)
	return nil
}

func brave(t *testing.T, handler http.HandlerFunc, budget Budget) *Brave {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	portal, err := config.Parse([]byte(`{"title": "T", "budget": {"currency": "USD", "monthly": 2, "monitoring": 0.5},
		"search": {"provider": "brave", "price_per_query": 0.005, "results": 5, "endpoint": "` + server.URL + `"}}`))
	require.NoError(t, err)
	b, err := NewBrave(portal, "key", budget)
	require.NoError(t, err)
	return b
}

func TestAnAnsweredQueryIsPaidWithinTheMonitoringLimit(t *testing.T) {
	budget := &ledger{}
	b := brave(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "key", r.Header.Get("X-Subscription-Token"))
		assert.Equal(t, "5", r.URL.Query().Get("count"))
		assert.Equal(t, "web", r.URL.Query().Get("result_filter"))
		_, _ = w.Write([]byte(`{"web": {"results": [{"url": "https://a.example/1"}, {"url": ""}, {"url": "https://b.example/2"}]}}`))
	}, budget)
	found, err := b.Search(context.Background(), Query{Text: "Tadao Ando"})
	require.NoError(t, err)
	assert.Equal(t, []string{"https://a.example/1", "https://b.example/2"}, found)
	assert.Equal(t, []int64{5000}, budget.settled)
	assert.Equal(t, [][]store.Limit{{
		{Amount: 2_000_000},
		{Purposes: store.MonitoringPurposes, Amount: 500_000},
	}}, budget.limits)
}

func TestARefusedQueryCostsNothing(t *testing.T) {
	budget := &ledger{}
	b := brave(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"type": "ErrorResponse", "error": {"code": "QUOTA_LIMITED", "detail": "The plan's quota is used up."}}`))
	}, budget)
	_, err := b.Search(context.Background(), Query{Text: "Tadao Ando"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "QUOTA_LIMITED The plan's quota is used up.")
	assert.Equal(t, []int64{0}, budget.settled)
}

func TestNoQueryIsSentOverTheBudget(t *testing.T) {
	asked := false
	b := brave(t, func(http.ResponseWriter, *http.Request) { asked = true }, &ledger{refuse: true})
	_, err := b.Search(context.Background(), Query{Text: "Tadao Ando"})
	assert.ErrorIs(t, err, store.ErrOverBudget)
	assert.False(t, asked)
}
