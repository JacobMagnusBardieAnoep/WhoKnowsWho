package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"time"
)

const (
	// userAgent names the bot and says where to read about it, so a site owner can find out
	// who is crawling and why.
	userAgent = "WhoKnowsBot/1.0 (+https://github.com/JacobMagnusBardieAnoep/WhoKnowsWho)"

	requestTimeout = 15 * time.Second
	maxPageBytes   = 5 << 20   // 5 MB
	maxRobotsBytes = 512 << 10 // RFC 9309: parse at least 500 KiB
	maxRedirects   = 10
)

var (
	errOffHostRedirect  = errors.New("redirected to another host")
	errRobotsRedirect   = errors.New("redirected to a path robots.txt disallows")
	errTooManyRedirects = errors.New("too many redirects")
)

// skipError is a page that was reached but not stored, with the reason that goes in the log
// and the summary.
type skipError struct {
	reason string
	detail string
}

func (e *skipError) Error() string {
	if e.detail == "" {
		return e.reason
	}
	return e.reason + ": " + e.detail
}

// Reasons a URL is skipped. They are also the keys of the summary.
const (
	reasonRobots       = "disallowed by robots.txt"
	reasonRobotsDown   = "robots.txt unavailable"
	reasonFetchFailed  = "fetch failed"
	reasonStatus       = "status is not 200"
	reasonNotFound     = "not found (404)"
	reasonDisambig     = "disambiguation page"
	reasonNotHTML      = "not HTML"
	reasonOffHost      = "redirected to another host"
	reasonDuplicate    = "already fetched"
	reasonLanguage     = "unsupported language"
	reasonNoTitle      = "no title"
	reasonTooLittle    = "too little text"
	reasonTitleTaken   = "title already used"
	reasonParseFailure = "unparsable HTML"
)

// response is what one HTTP request returned.
type response struct {
	status      int
	finalURL    *url.URL
	contentType string
	body        []byte
}

// fetcher makes the HTTP requests: one client, one User-Agent, a pause between requests to the
// same host, and robots.txt checked per host. It is used from a single goroutine.
type fetcher struct {
	client *http.Client
	delay  time.Duration
	last   map[string]time.Time    // when the last request to each host was sent
	robots map[string]*robotsRules // robots.txt per host, fetched once
}

func newFetcher(delay time.Duration) *fetcher {
	f := &fetcher{
		delay:  delay,
		last:   map[string]time.Time{},
		robots: map[string]*robotsRules{},
	}
	f.client = &http.Client{
		Timeout: requestTimeout,
		// A redirect must stay on the host we checked robots.txt for, and on a path it allows.
		// The robots.txt of another host has not been read, so following would be impolite.
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return errTooManyRedirects
			}
			if req.URL.Host != via[0].URL.Host {
				return errOffHostRedirect
			}
			if req.URL.Path != "/robots.txt" {
				if rules, ok := f.robots[req.URL.Host]; ok && !rules.allowed(requestPath(req.URL)) {
					return errRobotsRedirect
				}
			}
			return nil
		},
	}
	return f
}

// requestPath is the part of a URL that robots.txt rules are matched against.
func requestPath(u *url.URL) string {
	p := u.EscapedPath()
	if p == "" {
		p = "/"
	}
	if u.RawQuery != "" {
		p += "?" + u.RawQuery
	}
	return p
}

// hostDelay is the time to leave between two requests to a host: our own delay, or the
// Crawl-delay of the host's robots.txt if that is longer.
func (f *fetcher) hostDelay(host string) time.Duration {
	if rules, ok := f.robots[host]; ok {
		return max(f.delay, rules.crawlDelay)
	}
	return f.delay
}

// wait sleeps until a request to host is allowed, then records that one is being sent.
func (f *fetcher) wait(ctx context.Context, host string) error {
	if last, ok := f.last[host]; ok {
		if remaining := f.hostDelay(host) - time.Since(last); remaining > 0 {
			timer := time.NewTimer(remaining)
			defer timer.Stop()
			select {
			case <-timer.C:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	f.last[host] = time.Now()
	return nil
}

// do sends one GET (after waiting for the host's turn) and reads at most limit bytes of the body.
func (f *fetcher) do(ctx context.Context, u *url.URL, limit int64) (*response, error) {
	if err := f.wait(ctx, u.Host); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), http.NoBody)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "text/html")
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close() //nolint:errcheck // nothing to do about a failed close of a read-only body
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	if err != nil {
		return nil, err
	}
	return &response{
		status:      resp.StatusCode,
		finalURL:    resp.Request.URL,
		contentType: resp.Header.Get("Content-Type"),
		body:        body,
	}, nil
}

// robotsFor returns the rules of u's host, fetching /robots.txt the first time the host is seen.
// 2xx: parse it. 4xx: there are no rules, everything is allowed. Anything else (5xx, network
// error): treat the host as disallowed for this run.
func (f *fetcher) robotsFor(ctx context.Context, u *url.URL) *robotsRules {
	if rules, ok := f.robots[u.Host]; ok {
		return rules
	}
	robotsURL := &url.URL{Scheme: u.Scheme, Host: u.Host, Path: "/robots.txt"}
	rules := &robotsRules{unavailable: true}
	// The host is not in f.robots yet, so a redirect of robots.txt itself is not checked against it
	if resp, err := f.do(ctx, robotsURL, maxRobotsBytes); err == nil {
		switch {
		case resp.status >= 200 && resp.status < 300:
			rules = parseRobots(string(resp.body))
		case resp.status >= 400 && resp.status < 500:
			rules = &robotsRules{}
		}
	}
	if ctx.Err() != nil {
		return rules // cancelled: do not remember a guess
	}
	f.robots[u.Host] = rules
	return rules
}

// allowed checks robots.txt for u. The reason is empty when the fetch may go ahead.
func (f *fetcher) allowed(ctx context.Context, u *url.URL) (reason string) {
	rules := f.robotsFor(ctx, u)
	switch {
	case rules.unavailable:
		return reasonRobotsDown
	case !rules.allowed(requestPath(u)):
		return reasonRobots
	}
	return ""
}

// fetchPage downloads an HTML page. Anything that is not a 200 text/html response on the
// requested host is returned as a *skipError.
func (f *fetcher) fetchPage(ctx context.Context, u *url.URL) (*response, error) {
	resp, err := f.do(ctx, u, maxPageBytes)
	switch {
	case errors.Is(err, errOffHostRedirect):
		return nil, &skipError{reason: reasonOffHost}
	case errors.Is(err, errRobotsRedirect):
		return nil, &skipError{reason: reasonRobots, detail: "after a redirect"}
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case err != nil:
		return nil, &skipError{reason: reasonFetchFailed, detail: err.Error()}
	}
	if resp.finalURL.Host != u.Host {
		return nil, &skipError{reason: reasonOffHost}
	}
	if resp.status == http.StatusNotFound { // counted on its own: most guessed titles that miss end here
		return nil, &skipError{reason: reasonNotFound}
	}
	if resp.status != http.StatusOK {
		return nil, &skipError{reason: reasonStatus, detail: fmt.Sprint(resp.status)}
	}
	if mediaType, _, err := mime.ParseMediaType(resp.contentType); err != nil || mediaType != "text/html" {
		return nil, &skipError{reason: reasonNotHTML, detail: resp.contentType}
	}
	return resp, nil
}
