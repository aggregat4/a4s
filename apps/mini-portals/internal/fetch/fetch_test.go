package fetch

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/encoding/japanese"
)

const userAgent = "MiniPortals/1 (test)"

func newFetcher(interval time.Duration) *Fetcher {
	return New(Options{
		UserAgent:    userAgent,
		MaxBytes:     1 << 20,
		Timeout:      5 * time.Second,
		HostInterval: interval,
		AllowPrivate: true,
		Now:          func() time.Time { return time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC) },
	})
}

// site serves robots.txt and pages, and counts what it was asked for.
type site struct {
	robots   string
	robotsOK int // the status of robots.txt; 0 means 200
	pages    map[string]func(w http.ResponseWriter)
	agents   []string
	requests atomic.Int32
}

func (s *site) start(t *testing.T) string {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.requests.Add(1)
		s.agents = append(s.agents, r.UserAgent())
		if r.URL.Path == "/robots.txt" {
			if s.robotsOK != 0 {
				w.WriteHeader(s.robotsOK)
				return
			}
			_, _ = w.Write([]byte(s.robots))
			return
		}
		page, ok := s.pages[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		page(w)
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func htmlPage(body string) func(w http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(body))
	}
}

const article = `<!doctype html><html><head><title>Church of the Light | Architecture Daily</title></head>
<body><nav>Home · About</nav><article><h1>Church of the Light</h1>
<p>The chapel in Ibaraki, Osaka, was completed in 1989. A cross is cut into the concrete wall behind the altar, and daylight enters through it.</p>
<p>The building is a simple concrete box, crossed by a freestanding wall at fifteen degrees. Visitors enter between the two walls before they turn into the chapel.</p>
<p>The pews and the floor are made of dark-stained scaffolding planks, chosen for their low cost and their roughness.</p>
</article><footer>© Architecture Daily</footer></body></html>`

func TestFetchExtractsTheArticle(t *testing.T) {
	s := &site{pages: map[string]func(http.ResponseWriter){"/church": htmlPage(article)}}
	base := s.start(t)
	page, err := newFetcher(0).Fetch(context.Background(), base+"/church")
	require.NoError(t, err)
	assert.Equal(t, "Church of the Light | Architecture Daily", page.Title)
	assert.Contains(t, page.Text, "A cross is cut into the concrete wall behind the altar")
	assert.NotContains(t, page.Text, "Home · About")
	assert.Equal(t, base+"/church", page.FinalURL)
	assert.Equal(t, "text/html", page.ContentType)
	assert.Len(t, page.SHA256, 64)
	assert.Equal(t, time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC), page.Fetched)
	for _, agent := range s.agents {
		assert.Equal(t, userAgent, agent)
	}
}

func TestFetchDecodesShiftJIS(t *testing.T) {
	japaneseArticle := `<html><head><meta charset="Shift_JIS"><title>光の教会</title></head><body><article>
<p>光の教会は大阪府茨木市にある教会で、1989年に竣工した。祭壇の背後のコンクリートの壁に十字のスリットが切り込まれている。</p>
<p>建物は単純なコンクリートの箱で、十五度の角度で自立する壁に貫かれている。訪れる人は二つの壁の間を抜けて礼拝堂に入る。</p>
</article></body></html>`
	encoded, err := japanese.ShiftJIS.NewEncoder().String(japaneseArticle)
	require.NoError(t, err)
	s := &site{pages: map[string]func(http.ResponseWriter){"/hikari": func(w http.ResponseWriter) {
		// The header names no charset; the page's meta tag does.
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(encoded))
	}}}
	page, err := newFetcher(0).Fetch(context.Background(), s.start(t)+"/hikari")
	require.NoError(t, err)
	assert.Equal(t, "光の教会", page.Title)
	assert.Contains(t, page.Text, "祭壇の背後のコンクリートの壁に十字のスリット")
}

func TestFetchFollowsRobotsTxt(t *testing.T) {
	s := &site{
		robots: "User-agent: *\nDisallow: /private/\n\nUser-agent: OtherBot\nDisallow: /\n",
		pages: map[string]func(http.ResponseWriter){
			"/private/page": htmlPage(article),
			"/church":       htmlPage(article),
		},
	}
	base := s.start(t)
	f := newFetcher(0)
	_, err := f.Fetch(context.Background(), base+"/private/page")
	require.ErrorIs(t, err, ErrDisallowed)
	_, err = f.Fetch(context.Background(), base+"/church")
	require.NoError(t, err)
	// robots.txt was read once, and the disallowed page never.
	assert.Equal(t, int32(2), s.requests.Load())
}

func TestFetchWithoutRobotsTxtReadsTheSite(t *testing.T) {
	s := &site{robotsOK: http.StatusNotFound, pages: map[string]func(http.ResponseWriter){"/church": htmlPage(article)}}
	_, err := newFetcher(0).Fetch(context.Background(), s.start(t)+"/church")
	require.NoError(t, err)
}

func TestFetchStopsWhenRobotsTxtFails(t *testing.T) {
	s := &site{robotsOK: http.StatusServiceUnavailable, pages: map[string]func(http.ResponseWriter){"/church": htmlPage(article)}}
	_, err := newFetcher(0).Fetch(context.Background(), s.start(t)+"/church")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "robots.txt")
}

func TestFetchRejectsWhatIsNotAPage(t *testing.T) {
	s := &site{pages: map[string]func(http.ResponseWriter){
		"/plan.pdf": func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "application/pdf")
			_, _ = w.Write([]byte("%PDF-1.7"))
		},
	}}
	base := s.start(t)
	_, err := newFetcher(0).Fetch(context.Background(), base+"/plan.pdf")
	require.ErrorContains(t, err, "application/pdf")
	_, err = newFetcher(0).Fetch(context.Background(), base+"/missing")
	require.ErrorContains(t, err, "404")
	_, err = newFetcher(0).Fetch(context.Background(), "ftp://example.org/file")
	require.ErrorContains(t, err, "not a web address")
}

func TestFetchRefusesPrivateAddresses(t *testing.T) {
	s := &site{pages: map[string]func(http.ResponseWriter){"/church": htmlPage(article)}}
	base := s.start(t)
	f := New(Options{UserAgent: userAgent, MaxBytes: 1 << 20, Timeout: 5 * time.Second})
	_, err := f.Fetch(context.Background(), base+"/church")
	require.ErrorContains(t, err, "not a public address")
	assert.Zero(t, s.requests.Load())
}

func TestFetchWaitsBetweenRequestsToOneHost(t *testing.T) {
	s := &site{pages: map[string]func(http.ResponseWriter){"/church": htmlPage(article)}}
	base := s.start(t)
	f := New(Options{UserAgent: userAgent, MaxBytes: 1 << 20, Timeout: 5 * time.Second, HostInterval: 100 * time.Millisecond, AllowPrivate: true})
	start := time.Now()
	_, err := f.Fetch(context.Background(), base+"/church")
	require.NoError(t, err)
	// robots.txt, then the page: one interval between them.
	assert.GreaterOrEqual(t, time.Since(start), 100*time.Millisecond)
}

func TestFetchMarksLongPagesAsTruncated(t *testing.T) {
	long := "<html><body><article><p>" + strings.Repeat("Concrete and light. ", 200) + "</p></article></body></html>"
	s := &site{pages: map[string]func(http.ResponseWriter){"/long": htmlPage(long)}}
	f := New(Options{UserAgent: userAgent, MaxBytes: 1000, Timeout: 5 * time.Second, AllowPrivate: true})
	page, err := f.Fetch(context.Background(), s.start(t)+"/long")
	require.NoError(t, err)
	assert.True(t, page.Truncated)
}

func TestRobotsRules(t *testing.T) {
	rules := parseRobots(`# comments are ignored
User-agent: MiniPortals
User-agent: OtherBot
Disallow: /archive/
Allow: /archive/public/
Disallow: /*.pdf$

User-agent: *
Disallow: /
`)
	for path, want := range map[string]bool{
		"/":                       true,
		"/works/1":                true,
		"/archive/":               false,
		"/archive/2001":           false,
		"/archive/public/2001":    true,
		"/plans/church.pdf":       false,
		"/plans/church.pdf?print": true,
	} {
		assert.Equal(t, want, rules.allows("MiniPortals", path), path)
		assert.Equal(t, want, rules.allows("miniportals", path), path)
	}
	// Robots without a group of their own follow the * group.
	assert.False(t, rules.allows("SomeBot", "/works/1"))
	// No rules allow everything; an empty Disallow allows everything.
	assert.True(t, robots{}.allows("MiniPortals", "/anything"))
	assert.True(t, parseRobots("User-agent: *\nDisallow:\n").allows("MiniPortals", "/anything"))
	assert.Equal(t, "MiniPortals", robotsToken(userAgent))
}

func TestFetchKeepsTableCellsApart(t *testing.T) {
	page := `<html><head><title>Church of the Light</title></head><body><article>
<table><tr><th>Location</th><td>Ibaraki, Osaka</td></tr><tr><th>Completed</th><td>1989</td></tr></table>
<p>The chapel in Ibaraki, Osaka, was completed in 1989. A cross is cut into the concrete wall behind the altar, and daylight enters through it.</p>
<p>The building is a simple concrete box, crossed by a freestanding wall at fifteen degrees.<br>Visitors enter between the two walls.</p>
</article></body></html>`
	s := &site{pages: map[string]func(http.ResponseWriter){"/church": htmlPage(page)}}
	got, err := newFetcher(0).Fetch(context.Background(), s.start(t)+"/church")
	require.NoError(t, err)
	assert.NotContains(t, got.Text, "LocationIbaraki")
	assert.Contains(t, got.Text, "Location\n\nIbaraki, Osaka")
	assert.Contains(t, got.Text, "fifteen degrees.\nVisitors enter")
}

func TestFetchFileReadsWholeFilesWithinTheLimit(t *testing.T) {
	data := bytes.Repeat([]byte{0xff}, 1000)
	s := &site{robots: "User-agent: *\nDisallow: /private/\n", pages: map[string]func(http.ResponseWriter){
		"/photo.jpg": func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(data)
		},
		"/private/plan.jpg": func(w http.ResponseWriter) { _, _ = w.Write(data) },
		// The server promises more than it sends.
		"/cut.jpg": func(w http.ResponseWriter) {
			w.Header().Set("Content-Length", "2000")
			_, _ = w.Write(data)
		},
	}}
	base := s.start(t)
	f := newFetcher(0)
	file, err := f.FetchFile(context.Background(), base+"/photo.jpg", "image/*", 1000)
	require.NoError(t, err)
	assert.Equal(t, data, file.Data)
	assert.Equal(t, "image/jpeg", file.MediaType)

	_, err = f.FetchFile(context.Background(), base+"/photo.jpg", "image/*", 999)
	assert.ErrorIs(t, err, ErrTooLarge)
	_, err = f.FetchFile(context.Background(), base+"/private/plan.jpg", "image/*", 1000)
	assert.ErrorIs(t, err, ErrDisallowed)
	_, err = f.FetchFile(context.Background(), base+"/cut.jpg", "image/*", 5000)
	assert.Error(t, err, "an incomplete file is not kept")
}

func TestPagesListTheirPictures(t *testing.T) {
	s := &site{pages: map[string]func(http.ResponseWriter){"/church": htmlPage(`<!doctype html><html><head>
<title>Church of the Light</title><meta property="og:image" content="https://cdn.example.org/hero.jpg"></head>
<body><article><h1>Church of the Light</h1>
<p>The chapel in Ibaraki, Osaka, was completed in 1989. A cross is cut into the concrete wall behind the altar, and daylight enters through it.</p>
<img src="/img/inside-small.jpg" srcset="/img/inside-small.jpg 400w, /img/inside-large.jpg 1600w, /img/inside-medium.jpg 800w" alt="">
<img src="/img/icon.png" width="24" alt="">
<img src="/img/plan.svg" alt="">
<img src="data:image/gif;base64,R0lGODlhAQABAAAAACw=" alt="">
<img src="https://cdn.example.org/hero.jpg" alt="">
<p>The building is a simple concrete box, crossed by a freestanding wall at fifteen degrees. Visitors enter between the two walls before they turn into the chapel.</p>
</article></body></html>`)}}
	base := s.start(t)
	f := newFetcher(0)
	page, err := f.Fetch(context.Background(), base+"/church")
	require.NoError(t, err)
	want := []string{"https://cdn.example.org/hero.jpg", base + "/img/inside-large.jpg"}
	assert.Equal(t, want, page.Images)

	file, err := f.FetchFile(context.Background(), base+"/church", "text/html", 1<<20)
	require.NoError(t, err)
	title, images, err := PageImages(file)
	require.NoError(t, err)
	assert.Equal(t, "Church of the Light", title)
	assert.Equal(t, want, images)
}

func TestRequestsTakeTurnsPerSite(t *testing.T) {
	for host, want := range map[string]string{
		"en.wikipedia.org":      "wikimedia",
		"commons.wikimedia.org": "wikimedia",
		"upload.wikimedia.org":  "wikimedia",
		"thumb.wikimedia.org":   "wikimedia",
		"query.wikidata.org":    "wikimedia",
		"www.archdaily.com":     "archdaily.com",
		"archdaily.com":         "archdaily.com",
		"www.example.co.jp":     "example.co.jp",
		"WWW.Example.CO.JP.":    "example.co.jp",
		"127.0.0.1":             "127.0.0.1",
	} {
		assert.Equal(t, want, siteOf(host), host)
	}
}

func TestASiteAskingToWaitIsAskedOnceMore(t *testing.T) {
	var calls atomic.Int32
	s := &site{pages: map[string]func(http.ResponseWriter){
		"/busy.jpg": func(w http.ResponseWriter) {
			if calls.Add(1) == 1 {
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			_, _ = w.Write([]byte("picture"))
		},
		"/closed.jpg": func(w http.ResponseWriter) {
			w.Header().Set("Retry-After", "3600")
			w.WriteHeader(http.StatusServiceUnavailable)
		},
		"/limited.jpg": func(w http.ResponseWriter) {
			w.WriteHeader(http.StatusTooManyRequests)
		},
	}}
	base := s.start(t)
	f := New(Options{UserAgent: userAgent, MaxBytes: 1 << 20, Timeout: 5 * time.Second, AllowPrivate: true,
		MaxRetryWait: 1100 * time.Millisecond})

	start := time.Now()
	file, err := f.FetchFile(context.Background(), base+"/busy.jpg", "image/*", 1<<20)
	require.NoError(t, err)
	assert.Equal(t, "picture", string(file.Data))
	assert.GreaterOrEqual(t, time.Since(start), time.Second, "the wait the site asked for")
	assert.Equal(t, int32(2), calls.Load())

	// A wait longer than the portal's is not waited for, and a refusal
	// without one is not asked again.
	start = time.Now()
	_, err = f.FetchFile(context.Background(), base+"/closed.jpg", "image/*", 1<<20)
	assert.ErrorContains(t, err, "503")
	_, err = f.FetchFile(context.Background(), base+"/limited.jpg", "image/*", 1<<20)
	assert.ErrorContains(t, err, "429")
	assert.Less(t, time.Since(start), 4*time.Second)
}

func TestAPIsAreCalledWhateverRobotsTxtSays(t *testing.T) {
	s := &site{robots: "User-agent: *\nDisallow: /w/\n", pages: map[string]func(http.ResponseWriter){
		"/w/api.php": func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		},
	}}
	base := s.start(t)
	f := newFetcher(0)
	_, err := f.FetchFile(context.Background(), base+"/w/api.php", "application/json", 1<<20)
	assert.ErrorIs(t, err, ErrDisallowed)
	file, err := f.FetchAPI(context.Background(), base+"/w/api.php", "application/json", 1<<20)
	require.NoError(t, err)
	assert.Equal(t, "{}", string(file.Data))
}

func TestFailuresThatReadingAgainWouldNotMendAreLasting(t *testing.T) {
	status := func(code int) func(http.ResponseWriter) {
		return func(w http.ResponseWriter) { w.WriteHeader(code) }
	}
	s := &site{
		robots: "User-agent: *\nDisallow: /private/\n",
		pages: map[string]func(http.ResponseWriter){
			"/church":    htmlPage(article),
			"/forbidden": status(http.StatusForbidden),
			"/video":     htmlPage(`<!doctype html><html><head><title>A video</title></head><body><script>play()</script></body></html>`),
			"/plan.pdf": func(w http.ResponseWriter) {
				w.Header().Set("Content-Type", "application/pdf")
				_, _ = w.Write([]byte("%PDF-1.7"))
			},
			"/broken": status(http.StatusInternalServerError),
		},
	}
	base := s.start(t)
	f := newFetcher(0)
	for path, lasting := range map[string]bool{
		"/forbidden": true, "/missing": true, "/video": true, "/plan.pdf": true, "/private/page": true,
		"/broken": false,
	} {
		_, err := f.Fetch(context.Background(), base+path)
		require.Error(t, err, path)
		assert.Equal(t, lasting, Lasting(err), path)
	}
	_, err := f.Fetch(context.Background(), base+"/church")
	require.NoError(t, err)

	busy := &site{robotsOK: http.StatusServiceUnavailable, pages: map[string]func(http.ResponseWriter){"/church": htmlPage(article)}}
	_, err = newFetcher(0).Fetch(context.Background(), busy.start(t)+"/church")
	require.Error(t, err)
	assert.False(t, Lasting(err), "a robots.txt that fails for now")
}
