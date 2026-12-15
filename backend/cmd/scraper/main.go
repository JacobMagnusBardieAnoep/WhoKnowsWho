// Command scraper is a polite crawler that fetches selected web pages and stores them in the
// pages table, so the search engine can find them. It is a short-lived process that runs on
// demand (see Docs/search/scraper.md), separate from the web app.
package main

import (
	"bufio"
	"context"
	"database/sql"
	_ "embed" // for the //go:embed seed file
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" PostgreSQL driver for database/sql
)

// defaultSeeds is the list of pages to start from. go:embed packs it into the binary, so the
// scraper in the Docker image needs no extra files.
//
//go:embed seeds.txt
var defaultSeeds string

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// run is main with its inputs passed in, so tests can call it. It returns the exit code.
func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("scraper", flag.ContinueOnError)
	fs.SetOutput(stderr)
	seedsPath := fs.String("seeds", "", "file with one start URL per line (# starts a comment); default: the list built into the binary")
	maxPages := fs.Int("max-pages", 100, "most URLs to look at in total, stored or skipped")
	depth := fs.Int("depth", 0, "0 = only the seeds, 1 = the seeds and the links found on them")
	delay := fs.Duration("delay", time.Second, "least time between two requests to the same host (a longer Crawl-delay in robots.txt wins)")
	dryRun := fs.Bool("dry-run", false, "fetch and extract, print title, language and length, but do not write to the database")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *maxPages < 1 || *depth < 0 || *delay < 0 {
		_, _ = fmt.Fprintln(stderr, "scraper: -max-pages must be at least 1, -depth and -delay must not be negative")
		return 2
	}

	seedText := defaultSeeds
	if *seedsPath != "" {
		data, err := os.ReadFile(*seedsPath)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "scraper: read seeds: %v\n", err)
			return 1
		}
		seedText = string(data)
	}
	seeds, err := parseSeeds(seedText)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "scraper: invalid seeds: %v\n", err)
		return 1
	}

	var store pageStore = dryRunStore{}
	if !*dryRun {
		conn, err := openDB(ctx, getenv("DATABASE_URL"))
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "scraper: %v\n", err)
			return 1
		}
		defer conn.Close() //nolint:errcheck // the process is ending
		store = &sqlStore{db: conn}
	}

	c := &crawler{
		fetcher:  newFetcher(*delay),
		store:    store,
		maxPages: *maxPages,
		maxDepth: *depth,
		out:      stdout,
	}
	sum, err := c.run(ctx, seeds)
	_, _ = fmt.Fprintln(stdout, sum)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "scraper: stopped early: %v\n", err)
		return 1
	}
	return 0
}

// openDB connects to the PostgreSQL database in dsn. The scraper does one thing at a time, so
// it needs one connection.
func openDB(ctx context.Context, dsn string) (*sql.DB, error) {
	if dsn == "" {
		return nil, errors.New("DATABASE_URL is not set (use -dry-run to run without a database)")
	}
	conn, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	conn.SetMaxOpenConns(1)
	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// The error never includes the password, so it is safe to print
	if err := conn.PingContext(pingCtx); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("connect to database: %w", err)
	}
	return conn, nil
}

// parseSeeds reads the seed list: one URL per line, # starts a comment, blank lines are ignored.
// Every URL must be an absolute http or https URL.
func parseSeeds(text string) ([]string, error) {
	var seeds []string
	seen := map[string]bool{}
	scanner := bufio.NewScanner(strings.NewReader(text))
	for lineNo := 1; scanner.Scan(); lineNo++ {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		u, err := url.Parse(line)
		if err != nil || strings.ContainsAny(line, " \t") || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, fmt.Errorf("line %d: %q is not an absolute http or https URL", lineNo, line)
		}
		u.Fragment, u.RawFragment = "", ""
		if s := u.String(); !seen[s] {
			seen[s] = true
			seeds = append(seeds, s)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if len(seeds) == 0 {
		return nil, errors.New("no URLs")
	}
	return seeds, nil
}
