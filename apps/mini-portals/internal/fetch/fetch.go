// Package fetch reads web pages politely: it follows robots.txt, waits
// between requests to one host, bounds time and size, decodes the page's
// character set (Japanese sites often use Shift_JIS or EUC-JP) and extracts
// the article's text.
package fetch

import (
	"bytes"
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
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/go-shiori/go-readability"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"golang.org/x/net/html/charset"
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
}

// Fetcher reads pages. Its zero value is not usable; use New.
type Fetcher struct {
	userAgent    string
	maxBytes     int64
	hostInterval time.Duration
	client       *http.Client
	now          func() time.Time

	mu       sync.Mutex
	nextSlot map[string]time.Time // per host, when the next request may go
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

// Fetch reads the page at rawURL and extracts its text.
func (f *Fetcher) Fetch(ctx context.Context, rawURL string) (Page, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return Page{}, fmt.Errorf("%q is not a web address", rawURL)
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
		return Page{}, fmt.Errorf("the page answered %s", res.Status)
	}
	contentType := res.Header.Get("Content-Type")
	mediaType, _, _ := mime.ParseMediaType(contentType)
	switch mediaType {
	case "text/html", "application/xhtml+xml", "text/plain":
	default:
		return Page{}, fmt.Errorf("the address serves %q, not a web page", mediaType)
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
		return Page{}, fmt.Errorf("finding the page's text: %w", err)
	}
	page.Title = strings.TrimSpace(article.Title)
	page.Text = tidy(blockText(article.Node))
	if page.Text == "" {
		return Page{}, errors.New("the page has no readable text")
	}
	return page, nil
}

// get sends a GET once the host's turn has come.
func (f *Fetcher) get(ctx context.Context, rawURL, accept string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	if err := f.wait(ctx, req.URL.Host); err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", f.userAgent)
	req.Header.Set("Accept", accept)
	res, err := f.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("requesting %s: %w", req.URL.Host, err)
	}
	return res, nil
}

// wait blocks until a request to host may go.
func (f *Fetcher) wait(ctx context.Context, host string) error {
	f.mu.Lock()
	now := f.now()
	slot := f.nextSlot[host]
	if slot.Before(now) {
		slot = now
	}
	f.nextSlot[host] = slot.Add(f.hostInterval)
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
