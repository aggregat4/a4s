// Package webapi calls the web APIs the portal finds things with, such as
// Wikidata's and Openverse's, as a considerate client does: one request at a
// time to each, with a pause after it, a user agent that names the portal,
// and none while the service asks to be left alone.
//
// The package fetch is for reading sites, which have a robots.txt, and the
// package draft calls models, whose failed calls may cost money.
package webapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// Without word from a service on how long to stay away, the first pause is
// the shortest, and each in a row twice the one before.
const (
	shortestPause = time.Minute
	longestPause  = time.Hour
)

// Options configure a Client.
type Options struct {
	// Service is the service's name in errors, such as "Wikidata".
	Service   string
	UserAgent string
	// Timeout bounds each request.
	Timeout time.Duration
	// Interval is the pause between the end of a request and the next.
	Interval time.Duration
	// Wary takes 403 Forbidden and 503 Service Unavailable as being asked
	// to stay away, as 429 Too Many Requests always is. Without it, 503 is
	// only when it says for how long.
	Wary bool
	// Detail finds what the service says went wrong in the body of an
	// answer other than 200 OK. Nil leaves it out.
	Detail func(body []byte) string
	// Transport is for tests; nil means the network.
	Transport http.RoundTripper
}

// StatusError is an answer other than 200 OK.
type StatusError struct {
	Service string
	Code    int
	Status  string // such as "404 Not Found"
	Detail  string
}

func (e *StatusError) Error() string {
	message := e.Service + " answered " + e.Status
	if e.Detail != "" {
		message += ": " + e.Detail
	}
	return message
}

// PausedError tells that a service asked to be left alone, with Refusal.
// Nothing is asked until then.
type PausedError struct {
	Until   time.Time
	Refusal *StatusError
}

func (e *PausedError) Error() string {
	return fmt.Sprintf("%v (it is not asked again before %s)", e.Refusal, e.Until.UTC().Format("2 January 2006, 15:04 UTC"))
}

func (e *PausedError) Unwrap() error { return e.Refusal }

// Client calls one service. It may be used by several goroutines.
type Client struct {
	options Options
	client  *http.Client
	// turn holds the state while no request is under way. Who takes it out
	// may ask, and puts it back.
	turn chan state
}

type state struct {
	// next is when the next request may go.
	next time.Time
	// pause is set while the service wants to be left alone, and refused
	// counts its refusals in a row.
	pause   *PausedError
	refused int
}

// New returns a Client.
func New(options Options) *Client {
	c := &Client{
		options: options,
		client:  &http.Client{Timeout: options.Timeout, Transport: options.Transport},
		turn:    make(chan state, 1),
	}
	c.turn <- state{}
	return c
}

// Do sends req once its turn has come and returns the answer's body, of at
// most maxBytes. The error is a *PausedError while the service wants to be
// left alone, and a *StatusError for any other answer than 200 OK.
func (c *Client) Do(req *http.Request, maxBytes int64) ([]byte, error) {
	ctx := req.Context()
	var s state
	select {
	case s = <-c.turn:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { c.turn <- s }()

	now := time.Now()
	if s.pause != nil && now.Before(s.pause.Until) {
		return nil, s.pause
	}
	if err := sleep(ctx, s.next.Sub(now)); err != nil {
		return nil, err
	}
	body, header, err := c.send(req, maxBytes)
	now = time.Now()
	s.next = now.Add(c.options.Interval)
	var status *StatusError
	if errors.As(err, &status) {
		if asked, ok := retryAfter(header.Get("Retry-After"), now); c.refuses(status.Code, ok) {
			if !ok {
				asked = min(shortestPause<<min(s.refused, 10), longestPause)
			}
			s.refused++
			s.pause = &PausedError{Until: now.Add(asked), Refusal: status}
			return nil, s.pause
		}
	}
	if err != nil {
		return nil, err
	}
	s.pause, s.refused = nil, 0
	return body, nil
}

// refuses tells whether an answer asks to stay away.
func (c *Client) refuses(code int, saysHowLong bool) bool {
	switch code {
	case http.StatusTooManyRequests:
		return true
	case http.StatusServiceUnavailable:
		return saysHowLong || c.options.Wary
	case http.StatusForbidden:
		return c.options.Wary
	}
	return false
}

func (c *Client) send(req *http.Request, maxBytes int64) ([]byte, http.Header, error) {
	req.Header.Set("User-Agent", c.options.UserAgent)
	res, err := c.client.Do(req)
	if err != nil {
		// Leave out the request's address, which repeats what was asked.
		var uerr *url.Error
		if errors.As(err, &uerr) {
			err = uerr.Err
		}
		return nil, nil, fmt.Errorf("asking %s: %w", c.options.Service, err)
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(res.Body, maxBytes+1))
	if err != nil {
		return nil, nil, fmt.Errorf("reading %s's answer: %w", c.options.Service, err)
	}
	if res.StatusCode != http.StatusOK {
		status := &StatusError{Service: c.options.Service, Code: res.StatusCode, Status: res.Status}
		if c.options.Detail != nil {
			status.Detail = c.options.Detail(body)
		}
		return nil, res.Header, status
	}
	if int64(len(body)) > maxBytes {
		return nil, nil, fmt.Errorf("%s's answer is too long", c.options.Service)
	}
	return body, res.Header, nil
}

func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
	}
	// Both may have happened.
	return ctx.Err()
}

// retryAfter reads the header of that name, seconds or a date. It returns
// false when there is none that makes sense.
func retryAfter(header string, now time.Time) (time.Duration, bool) {
	if seconds, err := strconv.ParseInt(header, 10, 32); err == nil {
		return time.Duration(seconds) * time.Second, seconds > 0
	}
	if date, err := http.ParseTime(header); err == nil {
		return date.Sub(now), date.After(now)
	}
	return 0, false
}
