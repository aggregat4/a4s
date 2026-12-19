// Package search finds pages through a web search provider. Only the
// addresses of results are used: the portal reads each page itself, as it
// does a submitted one, and keeps nothing else of the provider's answer.
package search

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/config"
	"github.com/aggregat4/a4s/apps/mini-portals/internal/store"
)

// Query is one search.
type Query struct {
	Text string
	// Language and Country focus the results, such as "ja" and "JP";
	// empty leaves them to the provider.
	Language string
	Country  string
	// Freshness limits results to recent ones: "pd", "pw", "pm" or "py".
	Freshness string
}

// Searcher runs queries. Brave is one; tests use others.
type Searcher interface {
	Search(ctx context.Context, q Query) ([]string, error)
}

// Budget reserves and settles paid calls; the store is one.
type Budget interface {
	Reserve(ctx context.Context, purpose string, amount int64, limits []store.Limit, detail string) (int64, error)
	Settle(ctx context.Context, id, cost int64) error
}

// Brave searches with the Brave Search API, paying for each query out of
// the monitoring limit.
type Brave struct {
	endpoint string
	apiKey   string
	results  int
	price    int64 // per query, in millionths
	limits   []store.Limit
	budget   Budget
	client   *http.Client
}

// NewBrave returns a Brave searcher for a portal's settings and budget.
func NewBrave(portal config.Portal, apiKey string, budget Budget) (*Brave, error) {
	if portal.Search == nil {
		return nil, errors.New("search: the portal has no search settings")
	}
	if apiKey == "" {
		return nil, errors.New("search: Brave needs an API key")
	}
	return &Brave{
		endpoint: portal.Search.Endpoint,
		apiKey:   apiKey,
		results:  portal.Search.Results,
		price:    int64(math.Round(portal.Search.PricePerQuery * 1e6)),
		limits: []store.Limit{
			{Amount: int64(math.Round(portal.Budget.Monthly * 1e6))},
			{Purposes: store.MonitoringPurposes, Amount: int64(math.Round(portal.Budget.Monitoring * 1e6))},
		},
		budget: budget,
		client: &http.Client{Timeout: 30 * time.Second},
	}, nil
}

// Search runs a query and returns the addresses it found, best first.
func (b *Brave) Search(ctx context.Context, q Query) ([]string, error) {
	params := url.Values{
		"q":                {q.Text},
		"count":            {strconv.Itoa(b.results)},
		"result_filter":    {"web"},
		"extra_snippets":   {"false"},
		"text_decorations": {"false"},
	}
	if q.Language != "" {
		params.Set("search_lang", q.Language)
	}
	if q.Country != "" {
		params.Set("country", q.Country)
	}
	if q.Freshness != "" {
		params.Set("freshness", q.Freshness)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.endpoint+"?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Subscription-Token", b.apiKey)

	reservation, err := b.budget.Reserve(ctx, store.PurposeSearch, b.price, b.limits, "brave "+q.Text)
	if err != nil {
		return nil, err
	}
	// A query is paid for once Brave answers it; one that never reached
	// Brave, or that it refused, costs nothing.
	var spent int64
	defer func() { _ = b.budget.Settle(context.WithoutCancel(ctx), reservation, spent) }()
	res, err := b.client.Do(req)
	if err != nil {
		// Leave out the request's address, which repeats the query.
		var uerr *url.Error
		if errors.As(err, &uerr) {
			err = uerr.Err
		}
		return nil, fmt.Errorf("asking Brave: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(res.Body, 2<<20))
	if err != nil {
		return nil, fmt.Errorf("reading Brave's answer: %w", err)
	}
	if res.StatusCode != http.StatusOK {
		var failure struct {
			Error struct {
				Code   string `json:"code"`
				Detail string `json:"detail"`
			} `json:"error"`
		}
		if json.Unmarshal(body, &failure) == nil && failure.Error.Code != "" {
			return nil, fmt.Errorf("Brave answered %s: %s %s", res.Status, failure.Error.Code, failure.Error.Detail)
		}
		return nil, fmt.Errorf("Brave answered %s", res.Status)
	}
	spent = b.price
	var answer struct {
		Web struct {
			Results []struct {
				URL string `json:"url"`
			} `json:"results"`
		} `json:"web"`
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		return nil, fmt.Errorf("Brave's answer is not the JSON asked for: %w", err)
	}
	var found []string
	for _, r := range answer.Web.Results {
		if r.URL != "" {
			found = append(found, r.URL)
		}
	}
	return found, nil
}
