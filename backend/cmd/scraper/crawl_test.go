package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// request is one request that reached a test server.
type request struct {
	path      string
	userAgent string
	at        time.Time
}

// recorder remembers the requests a test server received.
type recorder struct {
	mu       sync.Mutex
	requests []request
}

func (r *recorder) add(req *http.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.requests = append(r.requests, request{req.URL.Path, req.UserAgent(), time.Now()})
}

func (r *recorder) all() []request {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]request(nil), r.requests...)
}

func (r *recorder) paths() []string {
	var paths []string
	for _, req := range r.all() {
		paths = append(paths, req.path)
	}
	return paths
}

// htmlPage builds an English page with enough text to be stored, linking to the given hrefs.
func htmlPage(lang, title string, hrefs ...string) string {
	var links strings.Builder
	for _, h := range hrefs {
		fmt.Fprintf(&links, `<a href="%s">link</a> `, h)
	}
	return fmt.Sprintf(`<html lang=%q><body><h1>%s</h1><p>%s</p><p>%s</p></body></html>`,
		lang, title, strings.Repeat("Words that fill a paragraph. ", 10), links.String())
}

// newCrawlSite starts the site the crawl tests run against, plus a second site that must never
// be contacted. It returns both with their request recorders.
func newCrawlSite(t *testing.T, robots string) (site *httptest.Server, siteReqs *recorder, other *httptest.Server, otherReqs *recorder) {
	t.Helper()
	otherReqs = &recorder{}
	other = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherReqs.add(r)
		_, _ = fmt.Fprint(w, "other")
	}))
	t.Cleanup(other.Close)

	siteReqs = &recorder{}
	mux := http.NewServeMux()
	mux.HandleFunc("/robots.txt", func(w http.ResponseWriter, _ *http.Request) { _, _ = fmt.Fprint(w, robots) })
	servePage := func(path, lang, title string, hrefs ...string) {
		mux.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = fmt.Fprint(w, htmlPage(lang, title, hrefs...))
		})
	}
	servePage("/a", "en", "Page A", "/b", "/private", "/text", "/redirect-off", other.URL+"/linked", "/b#section")
	servePage("/b", "en", "Page B", "/c")
	servePage("/c", "en", "Page C")
	servePage("/d", "en", "Page D")
	servePage("/private", "en", "Private page")
	servePage("/fr", "fr", "Page francaise")
	mux.HandleFunc("/text", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = fmt.Fprint(w, "plain text")
	})
	mux.HandleFunc("/redirect-off", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/landing", http.StatusFound)
	})
	mux.HandleFunc("/redirect-same", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/d", http.StatusFound)
	})
	mux.HandleFunc("/redirect-private", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/private", http.StatusFound)
	})
	site = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		siteReqs.add(r)
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(site.Close)
	return site, siteReqs, other, otherReqs
}

// memoryStore keeps saved pages in memory.
type memoryStore struct {
	pages []*page
}

func (m *memoryStore) save(_ context.Context, p *page) (outcome, error) {
	m.pages = append(m.pages, p)
	return outcomeInserted, nil
}

func (m *memoryStore) urls() []string {
	var urls []string
	for _, p := range m.pages {
		urls = append(urls, p.URL)
	}
	return urls
}

const testRobots = "User-agent: *\nDisallow: /private\n"

func runCrawl(t *testing.T, delay time.Duration, maxPages, maxDepth int, seeds []string) (summary, *memoryStore, string) {
	t.Helper()
	store := &memoryStore{}
	var out strings.Builder
	c := &crawler{fetcher: newFetcher(delay), store: store, maxPages: maxPages, maxDepth: maxDepth, out: &out}
	sum, err := c.run(t.Context(), seeds)
	if err != nil {
		t.Fatalf("crawl: %v", err)
	}
	return sum, store, out.String()
}

func TestCrawlSeedsOnly(t *testing.T) {
	site, siteReqs, _, otherReqs := newCrawlSite(t, testRobots)
	seeds := []string{"/a", "/private", "/text", "/redirect-off", "/redirect-private", "/redirect-same", "/missing", "/fr"}
	for i := range seeds {
		seeds[i] = site.URL + seeds[i]
	}

	sum, store, out := runCrawl(t, time.Millisecond, 100, 0, seeds)

	wantPaths := []string{"/robots.txt", "/a", "/text", "/redirect-off", "/redirect-private", "/redirect-same", "/d", "/missing", "/fr"}
	if got := siteReqs.paths(); !reflect.DeepEqual(got, wantPaths) {
		t.Errorf("requests =\n%v\nwant\n%v", got, wantPaths)
	}
	if got := otherReqs.paths(); len(got) != 0 {
		t.Errorf("the other host was contacted: %v", got)
	}
	for _, req := range siteReqs.all() {
		if want := "WhoKnowsBot/1.0 (+https://github.com/JacobMagnusBardieAnoep/WhoKnowsWho)"; req.userAgent != want {
			t.Errorf("%s sent User-Agent %q, want %q", req.path, req.userAgent, want)
		}
	}
	// The redirect to /d is stored under its final URL
	if got, want := store.urls(), []string{site.URL + "/a", site.URL + "/d"}; !reflect.DeepEqual(got, want) {
		t.Errorf("stored = %v, want %v", got, want)
	}
	wantSkipped := map[string]int{
		reasonRobots:   2, // /private, and the redirect to it
		reasonNotHTML:  1,
		reasonOffHost:  1,
		reasonNotFound: 1,
		reasonLanguage: 1,
	}
	if !reflect.DeepEqual(sum.skipped, wantSkipped) {
		t.Errorf("skipped = %v, want %v", sum.skipped, wantSkipped)
	}
	if sum.fetched != 7 || sum.inserted != 2 {
		t.Errorf("fetched, inserted = %d, %d; want 7, 2", sum.fetched, sum.inserted)
	}
	if !strings.Contains(sum.String(), "fetched=7 inserted=2 updated=0 skipped=6") {
		t.Errorf("summary line = %q", sum.String())
	}
	if !strings.Contains(out, "skipped  "+site.URL+"/private: "+reasonRobots) {
		t.Errorf("log lacks the robots skip:\n%s", out)
	}
}

func TestCrawlDepth(t *testing.T) {
	tests := []struct {
		name     string
		depth    int
		maxPages int
		want     []string // paths requested after /robots.txt
	}{
		{"depth 0 is the seed only", 0, 100, []string{"/a"}},
		// /b#section is the same URL as /b; /private is disallowed; the link to the other host is dropped
		{"depth 1 follows the links of the seed", 1, 100, []string{"/a", "/b", "/text", "/redirect-off"}},
		{"depth 2 follows links of links", 2, 100, []string{"/a", "/b", "/text", "/redirect-off", "/c"}},
		// /private takes a place in the budget even though it is not fetched
		{"max-pages caps the URLs looked at", 2, 2, []string{"/a", "/b"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			site, siteReqs, _, otherReqs := newCrawlSite(t, testRobots)
			runCrawl(t, time.Millisecond, tt.maxPages, tt.depth, []string{site.URL + "/a"})
			want := append([]string{"/robots.txt"}, tt.want...)
			if got := siteReqs.paths(); !reflect.DeepEqual(got, want) {
				t.Errorf("requests = %v, want %v", got, want)
			}
			if len(otherReqs.paths()) != 0 {
				t.Errorf("the other host was contacted: %v", otherReqs.paths())
			}
		})
	}
}

func TestCrawlVisitsEachURLOnce(t *testing.T) {
	site, siteReqs, _, _ := newCrawlSite(t, testRobots)
	// /redirect-same ends on /d, which is also a seed
	runCrawl(t, time.Millisecond, 100, 0, []string{site.URL + "/d", site.URL + "/d#again", site.URL + "/redirect-same", site.URL + "/d"})
	want := []string{"/robots.txt", "/d", "/redirect-same", "/d"}
	if got := siteReqs.paths(); !reflect.DeepEqual(got, want) {
		t.Errorf("requests = %v, want %v", got, want)
	}
}

func TestCrawlSkippedRobotsDown(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		t.Errorf("fetched %s although robots.txt failed", r.URL.Path)
	}))
	defer site.Close()
	sum, _, _ := runCrawl(t, time.Millisecond, 100, 0, []string{site.URL + "/a", site.URL + "/b"})
	if sum.skipped[reasonRobotsDown] != 2 || sum.fetched != 0 {
		t.Errorf("summary = %+v", sum)
	}
}

func TestCrawlRespectsDelay(t *testing.T) {
	tests := []struct {
		name    string
		robots  string
		delay   time.Duration
		minimum time.Duration
		// the Crawl-delay is only known after robots.txt, so the gap before the first page is the flag's
		firstGapIsFlagDelay bool
	}{
		{"delay flag", testRobots, 100 * time.Millisecond, 80 * time.Millisecond, false},
		{"longer crawl-delay wins", "User-agent: *\nCrawl-delay: 0.15\n", time.Millisecond, 120 * time.Millisecond, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			site, siteReqs, _, _ := newCrawlSite(t, tt.robots)
			runCrawl(t, tt.delay, 100, 0, []string{site.URL + "/b", site.URL + "/c"})
			reqs := siteReqs.all()
			if len(reqs) != 3 {
				t.Fatalf("got %d requests, want robots.txt and two pages", len(reqs))
			}
			first := 1
			if tt.firstGapIsFlagDelay {
				first = 2
			}
			for i := first; i < len(reqs); i++ {
				if gap := reqs[i].at.Sub(reqs[i-1].at); gap < tt.minimum {
					t.Errorf("gap between request %d and %d is %v, want at least %v", i-1, i, gap, tt.minimum)
				}
			}
		})
	}
}

func TestCrawlStopsWhenContextIsCancelled(t *testing.T) {
	site, siteReqs, _, _ := newCrawlSite(t, testRobots)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	c := &crawler{fetcher: newFetcher(time.Millisecond), store: &memoryStore{}, maxPages: 10, maxDepth: 0, out: &strings.Builder{}}
	_, err := c.run(ctx, []string{site.URL + "/a"})
	if err == nil {
		t.Error("run returned no error for a cancelled context")
	}
	if got := siteReqs.paths(); len(got) != 0 {
		t.Errorf("requests after cancel: %v", got)
	}
}
