package webapi

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// service answers in the place of the network, so that the tests run in
// synctest's own time.
type service struct {
	status     int
	retryAfter string
	asked      int
}

func (s *service) RoundTrip(r *http.Request) (*http.Response, error) {
	s.asked++
	header := http.Header{}
	if s.retryAfter != "" {
		header.Set("Retry-After", s.retryAfter)
	}
	return &http.Response{StatusCode: s.status, Status: http.StatusText(s.status), Header: header,
		Body: io.NopCloser(strings.NewReader("answer")), Request: r}, nil
}

func TestOnlyARefusalPauses(t *testing.T) {
	for _, test := range []struct {
		name       string
		status     int
		retryAfter string
		wary       bool
		pause      time.Duration // 0 for none
	}{
		{"too many requests", http.StatusTooManyRequests, "", false, time.Minute},
		{"too many requests, until later", http.StatusTooManyRequests, "7200", false, 2 * time.Hour},
		{"a time that makes no sense", http.StatusTooManyRequests, "-5", false, time.Minute},
		{"unavailable", http.StatusServiceUnavailable, "", false, 0},
		{"unavailable, until later", http.StatusServiceUnavailable, "30", false, 30 * time.Second},
		{"unavailable, to a wary client", http.StatusServiceUnavailable, "", true, time.Minute},
		{"forbidden", http.StatusForbidden, "", false, 0},
		{"forbidden, to a wary client", http.StatusForbidden, "", true, time.Minute},
		{"a server error", http.StatusInternalServerError, "30", true, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := &service{status: test.status, retryAfter: test.retryAfter}
				c := New(Options{Service: "Example", Transport: s, Wary: test.wary,
					Detail: func(body []byte) string { return string(body) }})
				ask := func() error {
					req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://example.org/?q=secret", nil)
					require.NoError(t, err)
					_, err = c.Do(req, 100)
					return err
				}
				err := ask()
				var status *StatusError
				require.ErrorAs(t, err, &status)
				assert.Equal(t, test.status, status.Code)
				assert.Contains(t, err.Error(), "Example answered "+http.StatusText(test.status)+": answer")
				var paused *PausedError
				if test.pause == 0 {
					assert.NotErrorAs(t, err, &paused)
					require.Error(t, ask())
					assert.Equal(t, 2, s.asked)
					return
				}
				require.ErrorAs(t, err, &paused)
				assert.Equal(t, test.pause, time.Until(paused.Until))
				s.status = http.StatusOK
				require.ErrorAs(t, ask(), &paused)
				assert.Equal(t, 1, s.asked, "nothing is asked during the pause")
				time.Sleep(test.pause)
				require.NoError(t, ask())
			})
		})
	}
}

func TestALongAnswerIsRefused(t *testing.T) {
	c := New(Options{Service: "Example", Transport: &service{status: http.StatusOK}})
	req, err := http.NewRequest(http.MethodGet, "https://example.org/", nil)
	require.NoError(t, err)
	_, err = c.Do(req, 3)
	assert.EqualError(t, err, "Example's answer is too long")
}
