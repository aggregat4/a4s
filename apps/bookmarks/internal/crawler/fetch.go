package crawler

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"mime"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"time"

	"github.com/aggregat4/a4s/pkg/publichttp"
	"golang.org/x/net/publicsuffix"
)

const (
	// Time between two requests to the same host.
	requestSpacing = 500 * time.Millisecond
	// How long to leave a host alone that is overloaded or cannot be reached,
	// if it does not say.
	hostPause = 5 * time.Minute
	// A host cannot ask for more than this.
	maxRetryAfter = 7 * 24 * time.Hour

	acceptPage  = "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"
	acceptImage = "image/avif,image/webp,image/svg+xml,image/*;q=0.9,*/*;q=0.8"
)

// fetcher downloads pages and images. It leaves time between the requests to a
// host, and leaves a host alone for as long as it asks to be.
type fetcher struct {
	client    *http.Client
	userAgent string
	spacing   time.Duration

	lastRequest map[string]time.Time
	pausedUntil map[string]time.Time
}

func newFetcher(client *http.Client, userAgent string, spacing time.Duration) *fetcher {
	return &fetcher{client: client, userAgent: userAgent, spacing: spacing,
		lastRequest: map[string]time.Time{}, pausedUntil: map[string]time.Time{}}
}

type fetchRequest struct {
	address string
	accept  string
	// referrer is the page that shows an image. As in a browser, another site
	// only learns the site of the page.
	referrer string
	// maxBytes tells from the content type how large the body can be. It is not
	// downloaded if that is 0.
	maxBytes func(contentType string) int
}

type fetched struct {
	// address is where redirects led.
	address     *url.URL
	contentType string
	// body is nil if it was not downloaded.
	body []byte
}

// hostPausedError means that there was no request, because the host is left
// alone.
type hostPausedError struct{ until time.Time }

func (e hostPausedError) Error() string {
	return "its host is left alone until " + e.until.Format(time.RFC3339)
}

// permanentError means that trying again is no use.
type permanentError struct{ error }

func (e permanentError) Unwrap() error { return e.error }

// retryAfterError is an answer that says when to try again.
type retryAfterError struct {
	error
	until time.Time
}

func (f *fetcher) fetch(ctx context.Context, request fetchRequest) (fetched, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, request.address, nil)
	if err != nil {
		return fetched{}, permanentError{err}
	}
	if (req.URL.Scheme != "http" && req.URL.Scheme != "https") || req.URL.Host == "" {
		return fetched{}, permanentError{errors.New("it is not a web address")}
	}
	host := req.URL.Host
	if until := f.pausedUntil[host]; time.Now().Before(until) {
		return fetched{}, hostPausedError{until}
	}
	if err := sleep(ctx, time.Until(f.lastRequest[host].Add(f.spacing))); err != nil {
		return fetched{}, err
	}
	defer func() { f.lastRequest[host] = time.Now() }()

	// Accept-Encoding is left to the client, which then also decompresses.
	req.Header.Set("User-Agent", f.userAgent)
	req.Header.Set("Accept", request.accept)
	req.Header.Set("Accept-Language", "en,*;q=0.5")
	if referrer := referrerFor(request.referrer, req.URL); referrer != "" {
		req.Header.Set("Referer", referrer)
	}
	// Some sites redirect until they get their cookie back. It is forgotten
	// after the request.
	jar, err := cookiejar.New(&cookiejar.Options{PublicSuffixList: publicsuffix.List})
	if err != nil {
		return fetched{}, err
	}
	client := *f.client
	client.Jar = jar

	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, publichttp.ErrNotPublic) {
			return fetched{}, permanentError{err}
		}
		// Other addresses of the host would only take as long to fail.
		f.pausedUntil[host] = time.Now().Add(hostPause)
		return fetched{}, err
	}
	defer resp.Body.Close()
	if err := f.checkStatus(resp, host); err != nil {
		return fetched{}, err
	}

	result := fetched{address: resp.Request.URL, contentType: resp.Header.Get("Content-Type")}
	body := bufio.NewReader(resp.Body)
	if saysNothing(result.contentType) {
		start, err := body.Peek(512) // as much as DetectContentType looks at
		if err != nil && err != io.EOF {
			return fetched{}, fmt.Errorf("reading the response: %w", err)
		}
		result.contentType = http.DetectContentType(start)
	}
	maxBytes := request.maxBytes(result.contentType)
	if maxBytes == 0 {
		return result, nil
	}
	tooLarge := permanentError{fmt.Errorf("it is larger than %d bytes", maxBytes)}
	if resp.ContentLength > int64(maxBytes) {
		return fetched{}, tooLarge
	}
	result.body, err = io.ReadAll(io.LimitReader(body, int64(maxBytes)+1))
	if err != nil {
		return fetched{}, fmt.Errorf("reading the response: %w", err)
	}
	if len(result.body) > maxBytes {
		return fetched{}, tooLarge
	}
	return result, nil
}

// saysNothing tells whether a content type only means that there are bytes.
// Some sites send PDFs like that, for browsers to save them.
func saysNothing(contentType string) bool {
	mediaType, _, _ := mime.ParseMediaType(contentType)
	switch mediaType {
	case "", "application/octet-stream", "binary/octet-stream":
		return true
	}
	return false
}

// checkStatus returns an error unless the response has what was asked for, and
// pauses the host if it is overloaded.
func (f *fetcher) checkStatus(resp *http.Response, host string) error {
	if resp.StatusCode >= 200 && resp.StatusCode <= 299 {
		return nil
	}
	err := fmt.Errorf("the server answered %s", resp.Status)
	switch resp.StatusCode {
	case http.StatusTooManyRequests, http.StatusServiceUnavailable:
		until := time.Now().Add(max(retryAfter(resp.Header, time.Now()), hostPause))
		f.pausedUntil[host] = until
		// The redirect may have led to another host.
		f.pausedUntil[resp.Request.URL.Host] = until
		return retryAfterError{err, until}
	case http.StatusRequestTimeout, http.StatusTooEarly:
		return err
	}
	if resp.StatusCode >= 400 && resp.StatusCode <= 499 {
		return permanentError{err}
	}
	return err
}

// retryAfter returns how long the Retry-After header asks to wait: a number of
// seconds or a date.
func retryAfter(header http.Header, now time.Time) time.Duration {
	value := header.Get("Retry-After")
	if value == "" {
		return 0
	}
	if seconds, err := strconv.ParseInt(value, 10, 64); err == nil {
		// Compared first, because a large number would overflow.
		return time.Duration(max(0, min(seconds, int64(maxRetryAfter/time.Second)))) * time.Second
	}
	date, err := http.ParseTime(value)
	if err != nil {
		return 0
	}
	return max(0, min(date.Sub(now), maxRetryAfter))
}

// nextAttempt decides what follows from a failed download: how many attempts
// count from now on, and when the next one may be.
func nextAttempt(err error, attempts, maxAttempts int, now time.Time) (int, time.Time) {
	var paused hostPausedError
	if errors.As(err, &paused) {
		return attempts, paused.until
	}
	var permanent permanentError
	if errors.As(err, &permanent) {
		return max(attempts+1, maxAttempts), now
	}
	attempts++
	next := now.Add(backoff(attempts))
	var asked retryAfterError
	if errors.As(err, &asked) && asked.until.After(next) {
		next = asked.until
	}
	return attempts, next
}

// backoff returns the time to wait after a number of failed attempts: about 5
// minutes, 30 minutes, 3 hours, 18 hours and then a day. It varies a little, so
// that downloads that failed together are not tried again together.
func backoff(attempts int) time.Duration {
	wait := 5 * time.Minute
	for i := 1; i < attempts && wait < 24*time.Hour; i++ {
		wait *= 6
	}
	wait = min(wait, 24*time.Hour)
	return wait + rand.N(wait/10)
}

// referrerFor returns the referrer that browsers send by default.
func referrerFor(page string, target *url.URL) string {
	from, err := url.Parse(page)
	if err != nil || from.Host == "" || (from.Scheme == "https" && target.Scheme != "https") {
		return ""
	}
	if from.Scheme == target.Scheme && from.Host == target.Host {
		from.Fragment, from.User = "", nil
		return from.String()
	}
	return from.Scheme + "://" + from.Host + "/"
}

func sleep(ctx context.Context, wait time.Duration) error {
	if wait <= 0 {
		return ctx.Err()
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(wait):
		return nil
	}
}
