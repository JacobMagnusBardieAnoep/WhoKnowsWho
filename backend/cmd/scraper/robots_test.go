package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func TestRobotsRules(t *testing.T) {
	tests := []struct {
		name    string
		robots  string
		allowed map[string]bool
	}{
		{
			name: "our group beats the star group",
			robots: `User-agent: *
Disallow: /

User-agent: WhoKnowsBot
Disallow: /private
`,
			allowed: map[string]bool{"/": true, "/wiki/Go": true, "/private": false, "/private/x": false},
		},
		{
			name: "star group applies when no group names us, product token is case-insensitive",
			robots: `User-agent: OtherBot
Disallow: /

User-agent: *
Disallow: /w/
`,
			allowed: map[string]bool{"/wiki/Go": true, "/w/index.php": false},
		},
		{
			name: "token matches in any case",
			robots: `user-agent: WHOKNOWSBOT
disallow: /x
`,
			allowed: map[string]bool{"/x": false, "/y": true},
		},
		{
			name: "longest match wins",
			robots: `User-agent: *
Disallow: /wiki/
Allow: /wiki/Go
Disallow: /wiki/Go/secret
`,
			allowed: map[string]bool{"/wiki/Other": false, "/wiki/Go": true, "/wiki/Go/secret": false, "/wiki/Go/public": true},
		},
		{
			name: "allow wins a tie",
			robots: `User-agent: *
Disallow: /page
Allow: /page
`,
			allowed: map[string]bool{"/page": true},
		},
		{
			name: "star wildcard and dollar anchor",
			robots: `User-agent: *
Disallow: /*.pdf$
Disallow: /tmp*/cache
Disallow: /end$
`,
			allowed: map[string]bool{
				"/a/b.pdf":      false,
				"/a/b.pdf?x=1":  true,
				"/a/b.pdfx":     true,
				"/tmp/cache":    false,
				"/tmp123/cache": false,
				"/tmp/other":    true,
				"/end":          false,
				"/end/more":     true,
			},
		},
		{
			name: "empty disallow allows everything, comments and unknown lines are ignored",
			robots: `# a comment
Sitemap: https://example.com/sitemap.xml
User-agent: *  # everyone
Disallow:
`,
			allowed: map[string]bool{"/": true, "/anything": true},
		},
		{
			name: "several user-agent lines share one group",
			robots: `User-agent: A
User-agent: WhoKnowsBot
Disallow: /shared
`,
			allowed: map[string]bool{"/shared": false, "/other": true},
		},
		{
			name:    "no rules at all",
			robots:  "",
			allowed: map[string]bool{"/": true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rules := parseRobots(tt.robots)
			for path, want := range tt.allowed {
				if got := rules.allowed(path); got != want {
					t.Errorf("allowed(%q) = %v, want %v", path, got, want)
				}
			}
		})
	}
}

func TestRobotsCrawlDelay(t *testing.T) {
	tests := []struct {
		name   string
		robots string
		want   time.Duration
	}{
		{"star group", "User-agent: *\nCrawl-delay: 5\n", 5 * time.Second},
		{"fraction", "User-agent: *\nCrawl-delay: 0.5\n", 500 * time.Millisecond},
		{"our group wins", "User-agent: *\nCrawl-delay: 5\n\nUser-agent: WhoKnowsBot\nCrawl-delay: 2\n", 2 * time.Second},
		{"another bot's delay is not ours", "User-agent: OtherBot\nCrawl-delay: 9\n", 0},
		{"not a number", "User-agent: *\nCrawl-delay: soon\n", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parseRobots(tt.robots).crawlDelay; got != tt.want {
				t.Errorf("crawlDelay = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRobotsStatusCodes(t *testing.T) {
	tests := []struct {
		name        string
		status      int
		body        string
		wantAllowed bool
	}{
		{"200 with rules", http.StatusOK, "User-agent: *\nDisallow: /nope\n", true},
		{"404 allows everything", http.StatusNotFound, "Disallow: /", true},
		{"403 allows everything", http.StatusForbidden, "", true},
		{"500 disallows everything", http.StatusInternalServerError, "", false},
		{"503 disallows everything", http.StatusServiceUnavailable, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hits := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits++
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer srv.Close()
			base, _ := url.Parse(srv.URL)
			f := newFetcher(0)
			u := *base
			u.Path = "/wiki/Go"
			if got := f.allowed(context.Background(), &u) == ""; got != tt.wantAllowed {
				t.Errorf("page allowed = %v, want %v", got, tt.wantAllowed)
			}
			u.Path = "/nope"
			wantNope := tt.wantAllowed && tt.status != http.StatusOK
			if got := f.allowed(context.Background(), &u) == ""; got != wantNope {
				t.Errorf("/nope allowed = %v, want %v", got, wantNope)
			}
			if hits != 1 {
				t.Errorf("robots.txt fetched %d times, want once per host", hits)
			}
		})
	}
}

func TestRobotsNetworkErrorDisallows(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	u, _ := url.Parse(srv.URL + "/page")
	srv.Close() // nothing listens any more
	f := newFetcher(0)
	if reason := f.allowed(context.Background(), u); reason != reasonRobotsDown {
		t.Errorf("reason = %q, want %q", reason, reasonRobotsDown)
	}
}
