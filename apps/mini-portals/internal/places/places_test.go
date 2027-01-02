package places

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/aggregat4/a4s/apps/mini-portals/internal/webapi"
)

// fakeNominatim answers in the place of the network, so that the tests run in
// synctest's own time.
type fakeNominatim struct {
	t       *testing.T
	answers map[string]string
	// refuse, when set, is the status of every answer.
	refuse     int
	retryAfter string
	takes      time.Duration
	asked      []string
	times      []time.Time
}

func (n *fakeNominatim) RoundTrip(r *http.Request) (*http.Response, error) {
	assert.Equal(n.t, "portal/1.0", r.UserAgent())
	name := r.URL.Query().Get("q")
	n.asked = append(n.asked, name)
	n.times = append(n.times, time.Now())
	select {
	case <-time.After(n.takes):
	case <-r.Context().Done():
		return nil, r.Context().Err()
	}
	status, body := http.StatusOK, n.answers[name]
	if body == "" {
		body = "[]"
	}
	if n.refuse != 0 {
		status, body = n.refuse, "no"
	}
	header := http.Header{}
	if n.retryAfter != "" {
		header.Set("Retry-After", n.retryAfter)
	}
	return &http.Response{StatusCode: status, Status: http.StatusText(status), Header: header, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

func testFinder(t *testing.T) (*Finder, *fakeNominatim) {
	n := &fakeNominatim{t: t, answers: map[string]string{}}
	return newFinder("https://nominatim.example/search", webapi.Options{UserAgent: "portal/1.0", Transport: n}), n
}

func TestFindAsksForEachNameInTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, n := testFinder(t)
		n.takes = 200 * time.Millisecond
		n.answers["Church of the Light"] = `[{"osm_type":"way","osm_id":1,"lat":"40.9","lon":"-124.1","name":"Church of the Light","display_name":"Church of the Light, California"}]`
		n.answers["光の教会"] = `[{"osm_type":"way","osm_id":2,"lat":"34.8185226","lon":"135.5371091","name":"Kasugaoka","display_name":"Kasugaoka, Ibaraki, Japan"}]`
		n.answers["Ibaraki Kasugaoka Church"] = n.answers["光の教会"]
		want := []Place{
			{Name: "Church of the Light", Address: "Church of the Light, California", Latitude: 40.9, Longitude: -124.1},
			{Name: "Kasugaoka", Address: "Kasugaoka, Ibaraki, Japan", Latitude: 34.8185226, Longitude: 135.5371091},
		}

		names := []string{"Church of the Light", "光の教会", "Ibaraki Kasugaoka Church", "4", "5", "6"}
		// Two curators at once share the queue.
		go func() { _, _ = f.Find(t.Context(), []string{"another curator's"}) }()
		found, err := f.Find(t.Context(), names)
		require.NoError(t, err)
		assert.Equal(t, want, found)
		synctest.Wait()
		assert.ElementsMatch(t, append([]string{"another curator's"}, names[:5]...), n.asked)
		for i := 1; i < len(n.times); i++ {
			// From the end of one to the start of the next.
			assert.Equal(t, n.takes+interval, n.times[i].Sub(n.times[i-1]))
		}

		// The answers are kept for a day.
		started := time.Now()
		found, err = f.Find(t.Context(), names)
		require.NoError(t, err)
		assert.Equal(t, want, found)
		assert.Len(t, n.asked, 6)
		assert.Equal(t, started, time.Now())
		time.Sleep(cacheTime)
		_, err = f.Find(t.Context(), names[:1])
		require.NoError(t, err)
		assert.Len(t, n.asked, 7)
	})
}

func TestFindStaysAwayWhenTold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, n := testFinder(t)
		paused := func(name string) time.Duration {
			t.Helper()
			_, err := f.Find(t.Context(), []string{name, "never asked"})
			var p *webapi.PausedError
			require.ErrorAs(t, err, &p)
			return time.Until(p.Until)
		}
		n.refuse, n.retryAfter = http.StatusTooManyRequests, "120"
		assert.Equal(t, 2*time.Minute, paused("A"))
		time.Sleep(time.Minute)
		assert.Equal(t, time.Minute, paused("B"))
		assert.Equal(t, []string{"A"}, n.asked, "nothing is asked during the pause")

		// A date, and then no word on how long: each pause doubles.
		time.Sleep(time.Minute)
		n.refuse, n.retryAfter = http.StatusServiceUnavailable, time.Now().Add(5*time.Minute).UTC().Format(http.TimeFormat)
		assert.Equal(t, 5*time.Minute, paused("A"))
		n.retryAfter = ""
		for _, want := range []time.Duration{4 * time.Minute, 8 * time.Minute, 16 * time.Minute, 32 * time.Minute, time.Hour, time.Hour} {
			time.Sleep(time.Hour)
			assert.Equal(t, want, paused("A"))
		}

		time.Sleep(time.Hour)
		n.refuse = 0
		_, err := f.Find(t.Context(), []string{"A"})
		require.NoError(t, err)
		n.refuse = http.StatusForbidden
		time.Sleep(interval)
		assert.Equal(t, time.Minute, paused("C"))
	})
}

func TestACancelledSearchAsksNothingMore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, n := testFinder(t)
		n.takes = time.Second
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		// Asked at 0 s; the next would be at 2.5 s.
		_, err := f.Find(ctx, []string{"A", "B", "C"})
		require.ErrorIs(t, err, context.DeadlineExceeded)
		time.Sleep(time.Minute)
		assert.Equal(t, []string{"A"}, n.asked)

		// Nor does one that is cancelled while it is being answered hold the
		// queue up, or count as an answer.
		ctx, cancel = context.WithTimeout(t.Context(), time.Second/2)
		defer cancel()
		_, err = f.Find(ctx, []string{"B"})
		require.ErrorIs(t, err, context.DeadlineExceeded)
		_, err = f.Find(t.Context(), []string{"B"})
		require.NoError(t, err)
		assert.Equal(t, []string{"A", "B", "B"}, n.asked)
	})
}
