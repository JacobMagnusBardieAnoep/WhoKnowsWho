package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"
)

// summary counts what a crawl did.
type summary struct {
	fetched   int // page requests sent (robots.txt requests are not counted)
	inserted  int
	updated   int
	extracted int // dry run: pages that would have been stored
	skipped   map[string]int
	duration  time.Duration
}

func (s summary) skippedTotal() int {
	total := 0
	for _, n := range s.skipped {
		total += n
	}
	return total
}

func (s summary) String() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "summary: fetched=%d inserted=%d updated=%d", s.fetched, s.inserted, s.updated)
	if s.extracted > 0 {
		fmt.Fprintf(&sb, " extracted=%d", s.extracted)
	}
	fmt.Fprintf(&sb, " skipped=%d", s.skippedTotal())
	if len(s.skipped) > 0 {
		var reasons []string
		for _, reason := range slices.Sorted(maps.Keys(s.skipped)) {
			reasons = append(reasons, fmt.Sprintf("%s=%d", reason, s.skipped[reason]))
		}
		fmt.Fprintf(&sb, " (%s)", strings.Join(reasons, ", "))
	}
	fmt.Fprintf(&sb, " duration=%s", s.duration.Round(time.Millisecond))
	return sb.String()
}

// crawler walks pages breadth first, from the seeds down to maxDepth levels of links.
type crawler struct {
	fetcher  *fetcher
	store    pageStore
	maxPages int
	maxDepth int
	out      io.Writer
}

type queued struct {
	url   string
	depth int
}

// run fetches the seeds and, up to maxDepth, the links found on them. It looks at no more than
// maxPages URLs in all, each URL once, and checks robots.txt before every fetch. Because that
// limit also applies to the URLs waiting in the queue, memory use stays bounded by maxPages.
// It stops early, still returning the summary so far, when ctx ends or the database fails.
func (c *crawler) run(ctx context.Context, seeds []string) (summary, error) {
	start := time.Now()
	sum := summary{skipped: map[string]int{}}
	seen := map[string]bool{}    // every URL ever queued
	fetched := map[string]bool{} // final URLs already read (redirects can lead to the same page)
	var queue []queued
	enqueue := func(rawURL string, depth int) {
		rawURL, _, _ = strings.Cut(rawURL, "#") // a fragment names a place in the page, not another page
		if len(seen) >= c.maxPages || seen[rawURL] {
			return
		}
		seen[rawURL] = true
		queue = append(queue, queued{rawURL, depth})
	}
	for _, seed := range seeds {
		enqueue(seed, 0)
	}

	var runErr error
	for len(queue) > 0 && runErr == nil {
		item := queue[0]
		queue = queue[1:]
		p, oc, err := c.visit(ctx, item.url, fetched, &sum)
		runErr = c.record(item.url, p, oc, err, &sum)
		if p != nil && item.depth < c.maxDepth { // p is set only for a page that was read
			for _, link := range p.Links {
				enqueue(link, item.depth+1)
			}
		}
	}
	sum.duration = time.Since(start)
	return sum, runErr
}

// record counts and prints the result of one visit. It returns the error that stops the crawl,
// or nil when the crawl goes on (also after a skipped URL).
func (c *crawler) record(rawURL string, p *page, oc outcome, err error, sum *summary) error {
	var skip *skipError
	if errors.As(err, &skip) {
		sum.skipped[skip.reason]++
		_, _ = fmt.Fprintf(c.out, "skipped  %s: %s\n", rawURL, skip)
		return nil
	}
	if err != nil {
		return err
	}
	switch oc {
	case outcomeInserted:
		sum.inserted++
	case outcomeUpdated:
		sum.updated++
	case outcomeExtracted:
		sum.extracted++
	}
	_, _ = fmt.Fprintf(c.out, "%-8s %s %q (%s, %d characters)\n", oc, p.URL, p.Title, p.Language, len([]rune(p.Content)))
	return nil
}

// visit handles one URL. It returns a *skipError for a URL that is left out, or any other
// error when the crawl must stop.
func (c *crawler) visit(ctx context.Context, rawURL string, fetched map[string]bool, sum *summary) (*page, outcome, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, "", &skipError{reason: reasonFetchFailed, detail: err.Error()}
	}
	if reason := c.fetcher.allowed(ctx, u); reason != "" {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		return nil, "", &skipError{reason: reason}
	}
	sum.fetched++
	resp, err := c.fetcher.fetchPage(ctx, u)
	if err != nil {
		return nil, "", err
	}
	final := *resp.finalURL
	final.Fragment, final.RawFragment = "", ""
	if fetched[final.String()] {
		return nil, "", &skipError{reason: reasonDuplicate, detail: final.String()}
	}
	fetched[final.String()] = true

	p, err := extractPage(resp.body, &final)
	if err != nil {
		return nil, "", err
	}
	oc, err := c.store.save(ctx, p)
	if err != nil {
		return nil, "", err
	}
	return p, oc, nil
}
