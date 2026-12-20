// Package fetch reads web pages politely: it follows robots.txt, waits
// between requests to one host, bounds time and size, decodes the page's
// character set (Japanese sites often use Shift_JIS or EUC-JP) and extracts
// the article's text.
package fetch

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/go-shiori/go-readability"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"golang.org/x/net/html/charset"
	"golang.org/x/net/publicsuffix"
)

// Page is what was read from a URL.
type Page struct {
	URL         string
	FinalURL    string
	Fetched     time.Time
	ContentType string
	Title       string
	Text        string
	SHA256      string // of the bytes read
	Truncated   bool   // the page was longer than the size limit
	// Images are the addresses of the page's pictures, best first: its
	// og:image, then the images in its article. Icons and data: URLs are
	// left out.
	Images []string
}

// Fetcher reads pages. Its zero value is not usable; use New.
type Fetcher struct {
	userAgent    string
	maxBytes     int64
	hostInterval time.Duration
	maxRetryWait time.Duration
	client       *http.Client
	now          func() time.Time

	mu       sync.Mutex
	nextSlot map[string]time.Time // per site, when the next request may go
	robots   map[string]robotsEntry
}

type robotsEntry struct {
	rules   robots
	fetched time.Time
}

// Options configure a Fetcher.
type Options struct {
	UserAgent    string
	MaxBytes     int64
	Timeout      time.Duration
	HostInterval time.Duration
	// MaxRetryWait is the longest a Retry-After is waited for before
	// asking again; longer waits give up. Zero means a minute.
	MaxRetryWait time.Duration
	// AllowPrivate lets the fetcher reach loopback and private addresses.
	// Only tests set it: a portal reads the public web.
	AllowPrivate bool
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

// New returns a Fetcher.
func New(opts Options) *Fetcher {
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	if !opts.AllowPrivate {
		dialer.Control = refusePrivate
	}
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: opts.Timeout,
		MaxIdleConnsPerHost:   2,
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &Fetcher{
		userAgent:    opts.UserAgent,
		maxBytes:     opts.MaxBytes,
		hostInterval: opts.HostInterval,
		maxRetryWait: cmp.Or(opts.MaxRetryWait, time.Minute),
		now:          now,
		client: &http.Client{
			Transport: transport,
			Timeout:   opts.Timeout,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 5 {
					return errors.New("too many redirects")
				}
				if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
					return fmt.Errorf("redirect to %s", req.URL.Scheme)
				}
				return nil
			},
		},
		nextSlot: map[string]time.Time{},
		robots:   map[string]robotsEntry{},
	}
}

// refusePrivate stops connections to addresses that are not on the public
// internet, so that a submitted URL cannot reach the server's own network.
func refusePrivate(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	if ip == nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsUnspecified() || ip.IsMulticast() || ip.IsInterfaceLocalMulticast() {
		return fmt.Errorf("%s is not a public address", host)
	}
	return nil
}

// ErrDisallowed is returned when robots.txt asks robots not to read a page.
var ErrDisallowed = errors.New("the site's robots.txt asks robots not to read this page")

// Lasting tells whether Fetch failed in a way that reading the page again
// would not mend: the site keeps robots out or refuses the page, or what
// it serves is no page with text. Timeouts, busy sites and server errors
// pass, and are not lasting.
func Lasting(err error) bool {
	var u *unreadableError
	return errors.Is(err, ErrDisallowed) || errors.As(err, &u)
}

type unreadableError struct{ message string }

func (e *unreadableError) Error() string { return e.message }

func unreadable(format string, args ...any) error {
	return &unreadableError{message: fmt.Sprintf(format, args...)}
}

// lastingStatus tells whether a page's status says that asking again
// would not help: a client error other than a timeout or too many
// requests.
func lastingStatus(code int) bool {
	return code >= 400 && code < 500 && code != http.StatusRequestTimeout && code != http.StatusTooManyRequests
}

// Fetch reads the page at rawURL and extracts its text.
func (f *Fetcher) Fetch(ctx context.Context, rawURL string) (Page, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return Page{}, unreadable("%q is not a web address", rawURL)
	}
	allowed, err := f.allowed(ctx, u)
	if err != nil {
		return Page{}, err
	}
	if !allowed {
		return Page{}, ErrDisallowed
	}
	res, err := f.get(ctx, u.String(), "text/html,application/xhtml+xml,text/plain;q=0.9")
	if err != nil {
		return Page{}, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		if lastingStatus(res.StatusCode) {
			return Page{}, unreadable("the page answered %s", res.Status)
		}
		return Page{}, fmt.Errorf("the page answered %s", res.Status)
	}
	contentType := res.Header.Get("Content-Type")
	mediaType, _, _ := mime.ParseMediaType(contentType)
	switch mediaType {
	case "text/html", "application/xhtml+xml", "text/plain":
	default:
		return Page{}, unreadable("the address serves %q, not a web page", mediaType)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, f.maxBytes+1))
	if err != nil {
		return Page{}, fmt.Errorf("reading the page: %w", err)
	}
	page := Page{URL: rawURL, FinalURL: res.Request.URL.String(), Fetched: f.now().UTC(), ContentType: mediaType}
	if int64(len(body)) > f.maxBytes {
		body, page.Truncated = body[:f.maxBytes], true
	}
	sum := sha256.Sum256(body)
	page.SHA256 = hex.EncodeToString(sum[:])
	decoded, err := charset.NewReader(bytes.NewReader(body), contentType)
	if err != nil {
		return Page{}, fmt.Errorf("decoding the page: %w", err)
	}
	if mediaType == "text/plain" {
		text, err := io.ReadAll(decoded)
		if err != nil {
			return Page{}, fmt.Errorf("decoding the page: %w", err)
		}
		page.Text = tidy(string(text))
		return page, nil
	}
	article, err := readability.FromReader(decoded, res.Request.URL)
	if err != nil {
		return Page{}, unreadable("finding the page's text: %v", err)
	}
	page.Title = strings.TrimSpace(article.Title)
	page.Images = pageImages(res.Request.URL, article.Image, article.Node)
	page.Text = tidy(blockText(article.Node))
	if page.Text == "" {
		return Page{}, unreadable("the page has no readable text")
	}
	return page, nil
}

// Status is how an address answered a check.
type Status struct {
	Code     int
	Text     string // such as "404 Not Found"
	FinalURL string // where redirects led
}

// Check asks for the address, as a link checker does, without reading what
// it serves. It follows redirects and robots.txt, and fails with
// ErrDisallowed when robots.txt keeps robots out.
func (f *Fetcher) Check(ctx context.Context, rawURL string) (Status, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return Status{}, fmt.Errorf("%q is not a web address", rawURL)
	}
	allowed, err := f.allowed(ctx, u)
	if err != nil {
		return Status{}, err
	}
	if !allowed {
		return Status{}, ErrDisallowed
	}
	res, err := f.get(ctx, u.String(), "text/html,application/xhtml+xml,*/*;q=0.8")
	if err != nil {
		return Status{}, err
	}
	_ = res.Body.Close()
	return Status{Code: res.StatusCode, Text: res.Status, FinalURL: res.Request.URL.String()}, nil
}

// ErrTooLarge is returned when a file is larger than the limit. Nothing of
// it is kept.
var ErrTooLarge = errors.New("the file is larger than the portal takes")

// File is a file read whole, such as an image.
type File struct {
	FinalURL string
	// ContentType is the header as sent, with its parameters; MediaType
	// is its media type alone.
	ContentType string
	MediaType   string
	Data        []byte
}

// FetchFile reads the file at rawURL whole, following robots.txt like Fetch.
// A file larger than maxBytes is refused while reading, and one cut short
// is an error, so that no incomplete file is kept.
func (f *Fetcher) FetchFile(ctx context.Context, rawURL, accept string, maxBytes int64) (File, error) {
	return f.fetchFile(ctx, rawURL, accept, maxBytes, true)
}

// FetchAPI reads the answer of a web API whole, like FetchFile, but without
// asking robots.txt, which speaks to crawlers: an API a site offers to
// tools, such as Wikimedia Commons', is meant to be called. Calls still
// wait their turn at the site.
func (f *Fetcher) FetchAPI(ctx context.Context, rawURL, accept string, maxBytes int64) (File, error) {
	return f.fetchFile(ctx, rawURL, accept, maxBytes, false)
}

func (f *Fetcher) fetchFile(ctx context.Context, rawURL, accept string, maxBytes int64, robots bool) (File, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return File{}, fmt.Errorf("%q is not a web address", rawURL)
	}
	if robots {
		allowed, err := f.allowed(ctx, u)
		if err != nil {
			return File{}, err
		}
		if !allowed {
			return File{}, ErrDisallowed
		}
	}
	res, err := f.get(ctx, u.String(), accept)
	if err != nil {
		return File{}, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return File{}, fmt.Errorf("the address answered %s", res.Status)
	}
	if res.ContentLength > maxBytes {
		return File{}, ErrTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxBytes+1))
	if err != nil {
		return File{}, fmt.Errorf("reading the file: %w", err)
	}
	if int64(len(data)) > maxBytes {
		return File{}, ErrTooLarge
	}
	if res.ContentLength >= 0 && int64(len(data)) != res.ContentLength {
		return File{}, errors.New("the file was cut short")
	}
	contentType := res.Header.Get("Content-Type")
	mediaType, _, _ := mime.ParseMediaType(contentType)
	return File{FinalURL: res.Request.URL.String(), ContentType: contentType, MediaType: mediaType, Data: data}, nil
}

// get sends a GET once the site's turn has come. A site that answers 429
// Too Many Requests or 503 Service Unavailable with a Retry-After of at
// most maxRetryWait is asked once more after that time; until then no
// request goes to the site.
func (f *Fetcher) get(ctx context.Context, rawURL, accept string) (*http.Response, error) {
	for attempt := 1; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, err
		}
		key := siteOf(req.URL.Hostname())
		if err := f.wait(ctx, key); err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", f.userAgent)
		req.Header.Set("Accept", accept)
		res, err := f.client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("requesting %s: %w", req.URL.Host, err)
		}
		if res.StatusCode != http.StatusTooManyRequests && res.StatusCode != http.StatusServiceUnavailable {
			return res, nil
		}
		delay, ok := f.retryAfter(res.Header.Get("Retry-After"))
		if !ok {
			return res, nil
		}
		// The site's wish holds for every request to it, but never stalls
		// the portal for longer than it would wait itself.
		f.holdOff(key, min(delay, f.maxRetryWait))
		if attempt > 1 || delay > f.maxRetryWait {
			return res, nil
		}
		_ = res.Body.Close()
	}
}

// retryAfter reads a Retry-After header: seconds, or an HTTP date.
func (f *Fetcher) retryAfter(header string) (time.Duration, bool) {
	header = strings.TrimSpace(header)
	if header == "" {
		return 0, false
	}
	if seconds, err := strconv.Atoi(header); err == nil {
		return max(0, time.Duration(seconds)*time.Second), seconds >= 0
	}
	when, err := http.ParseTime(header)
	if err != nil {
		return 0, false
	}
	return max(0, when.Sub(f.now())), true
}

// holdOff keeps requests from a site for delay.
func (f *Fetcher) holdOff(key string, delay time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if until := f.now().Add(delay); f.nextSlot[key].Before(until) {
		f.nextSlot[key] = until
	}
}

// operators group the domains one organization serves a site from, so that
// they wait their turn together: Wikipedia's pages, Wikidata, Commons and
// their files come from one operator.
var operators = map[string]string{
	"wikipedia.org": "wikimedia",
	"wikimedia.org": "wikimedia",
	"wikidata.org":  "wikimedia",
}

// siteOf is what requests take turns at: the operator of a domain, else the
// domain under its public suffix (example.co.jp for www.example.co.jp), else
// the host itself, such as an IP address.
func siteOf(host string) string {
	domain, err := publicsuffix.EffectiveTLDPlusOne(strings.ToLower(strings.TrimSuffix(host, ".")))
	if err != nil {
		return host
	}
	if operator, ok := operators[domain]; ok {
		return operator
	}
	return domain
}

// wait blocks until a request to a site may go.
func (f *Fetcher) wait(ctx context.Context, key string) error {
	f.mu.Lock()
	now := f.now()
	slot := f.nextSlot[key]
	if slot.Before(now) {
		slot = now
	}
	f.nextSlot[key] = slot.Add(f.hostInterval)
	f.mu.Unlock()
	delay := slot.Sub(now)
	if delay <= 0 {
		return nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// robotsTTL is how long a site's robots.txt is kept.
const robotsTTL = time.Hour

// allowed tells whether the site's robots.txt lets us read u. Following
// RFC 9309, a missing robots.txt allows everything and one that cannot be
// reached allows nothing.
func (f *Fetcher) allowed(ctx context.Context, u *url.URL) (bool, error) {
	origin := u.Scheme + "://" + u.Host
	f.mu.Lock()
	entry, ok := f.robots[origin]
	f.mu.Unlock()
	if !ok || f.now().Sub(entry.fetched) > robotsTTL {
		rules, err := f.fetchRobots(ctx, origin)
		if err != nil {
			return false, err
		}
		entry = robotsEntry{rules: rules, fetched: f.now()}
		f.mu.Lock()
		f.robots[origin] = entry
		f.mu.Unlock()
	}
	path := u.EscapedPath()
	if path == "" {
		path = "/"
	}
	if u.RawQuery != "" {
		path += "?" + u.RawQuery
	}
	return entry.rules.allows(robotsToken(f.userAgent), path), nil
}

func (f *Fetcher) fetchRobots(ctx context.Context, origin string) (robots, error) {
	res, err := f.get(ctx, origin+"/robots.txt", "text/plain")
	if err != nil {
		return nil, fmt.Errorf("reading robots.txt: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	switch {
	case res.StatusCode >= 500:
		return nil, fmt.Errorf("the site's robots.txt answered %s; trying again later", res.Status)
	case res.StatusCode >= 400:
		return robots{}, nil
	case res.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("the site's robots.txt answered %s", res.Status)
	}
	// RFC 9309 asks crawlers to read at least 500 KiB.
	body, err := io.ReadAll(io.LimitReader(res.Body, 512<<10))
	if err != nil {
		return nil, fmt.Errorf("reading robots.txt: %w", err)
	}
	return parseRobots(string(body)), nil
}

// blockText is the text of an HTML tree with a line break around each
// block, so that table cells and list items do not run together.
func blockText(root *html.Node) string {
	if root == nil {
		return ""
	}
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		switch n.Type {
		case html.TextNode:
			b.WriteString(n.Data)
			return
		case html.ElementNode:
			switch n.DataAtom {
			case atom.Script, atom.Style, atom.Noscript, atom.Template:
				return
			case atom.Br:
				b.WriteString("\n")
				return
			}
		}
		block := n.Type == html.ElementNode && blocks[n.DataAtom]
		if block {
			b.WriteString("\n")
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
		if block {
			b.WriteString("\n")
		}
	}
	walk(root)
	return b.String()
}

var blocks = map[atom.Atom]bool{
	atom.Address: true, atom.Article: true, atom.Aside: true, atom.Blockquote: true, atom.Caption: true,
	atom.Dd: true, atom.Div: true, atom.Dl: true, atom.Dt: true, atom.Figcaption: true, atom.Figure: true,
	atom.Footer: true, atom.H1: true, atom.H2: true, atom.H3: true, atom.H4: true, atom.H5: true, atom.H6: true,
	atom.Header: true, atom.Hr: true, atom.Li: true, atom.Main: true, atom.Nav: true, atom.Ol: true, atom.P: true,
	atom.Pre: true, atom.Section: true, atom.Table: true, atom.Td: true, atom.Th: true, atom.Tr: true, atom.Ul: true,
}

// tidy trims each line and keeps at most one empty line between
// paragraphs.
func tidy(text string) string {
	var b strings.Builder
	blank := false
	for _, line := range strings.Split(text, "\n") {
		line = strings.Join(strings.Fields(line), " ")
		if line == "" {
			blank = b.Len() > 0
			continue
		}
		if blank {
			b.WriteString("\n\n")
		} else if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(line)
		blank = false
	}
	return b.String()
}

// pageImages lists a page's pictures: the og:image readability found, then
// the images in the article, as absolute addresses without duplicates.
func pageImages(base *url.URL, ogImage string, article *html.Node) []string {
	var found []string
	seen := map[string]bool{}
	add := func(raw string) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return
		}
		ref, err := url.Parse(raw)
		if err != nil {
			return
		}
		u := base.ResolveReference(ref)
		if u.Scheme != "http" && u.Scheme != "https" {
			return
		}
		u.Fragment = ""
		if lower := strings.ToLower(u.Path); strings.HasSuffix(lower, ".svg") || strings.HasSuffix(lower, ".ico") {
			return
		}
		if s := u.String(); !seen[s] {
			seen[s] = true
			found = append(found, s)
		}
	}
	add(ogImage)
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.DataAtom == atom.Img && !tiny(n) {
			add(largestSource(n))
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	if article != nil {
		walk(article)
	}
	return found
}

// tiny tells whether an img says it is smaller than a picture worth
// keeping, such as an icon or a tracking pixel.
func tiny(img *html.Node) bool {
	for _, a := range img.Attr {
		if a.Key == "width" || a.Key == "height" {
			var n int
			if _, err := fmt.Sscanf(a.Val, "%d", &n); err == nil && n > 0 && n < 100 {
				return true
			}
		}
	}
	return false
}

// largestSource picks the widest candidate of an img's srcset, else its src.
func largestSource(img *html.Node) string {
	var src, srcset string
	for _, a := range img.Attr {
		switch a.Key {
		case "src":
			src = a.Val
		case "srcset":
			srcset = a.Val
		}
	}
	best, bestWidth := src, 0
	for candidate := range strings.SplitSeq(srcset, ",") {
		fields := strings.Fields(candidate)
		if len(fields) == 0 {
			continue
		}
		width := 1
		if len(fields) > 1 && strings.HasSuffix(fields[1], "w") {
			_, _ = fmt.Sscanf(fields[1], "%dw", &width)
		}
		if width > bestWidth {
			best, bestWidth = fields[0], width
		}
	}
	if strings.HasPrefix(best, "data:") {
		return ""
	}
	return best
}

// PageImages finds the title and the pictures of a web page read with
// FetchFile.
func PageImages(file File) (title string, images []string, err error) {
	base, err := url.Parse(file.FinalURL)
	if err != nil {
		return "", nil, err
	}
	decoded, err := charset.NewReader(bytes.NewReader(file.Data), file.ContentType)
	if err != nil {
		return "", nil, fmt.Errorf("decoding the page: %w", err)
	}
	article, err := readability.FromReader(decoded, base)
	if err != nil {
		return "", nil, fmt.Errorf("finding the page's pictures: %w", err)
	}
	return strings.TrimSpace(article.Title), pageImages(base, article.Image, article.Node), nil
}
