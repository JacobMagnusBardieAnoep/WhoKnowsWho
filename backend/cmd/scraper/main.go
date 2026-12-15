// Command scraper is a polite crawler that fetches web pages and stores them in the pages table,
// so the search engine can find them. By default it decides what to fetch from the search log:
// the Wikipedia articles for the searches that found nothing. It is a short-lived process that
// a scheduled workflow starts every night (see Docs/search/scraper.md), separate from the web app.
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

// defaultSeeds is the hand-picked list used with -seeds builtin: the pages we chose on 2026-12-15
// from the searches in the nginx log, before the search log existed. go:embed packs it into the
// binary, so the scraper in the Docker image needs no extra files.
//
//go:embed seeds.txt
var defaultSeeds string

// builtinSeeds is the -seeds value that selects defaultSeeds.
const builtinSeeds = "builtin"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// options are the command-line flags.
type options struct {
	seeds       string
	maxPages    int
	depth       int
	delay       time.Duration
	dryRun      bool
	days        int
	minSearches int
}

// parseOptions reads the flags. ok is false when the program should exit with code at once.
func parseOptions(args []string, stderr io.Writer) (opts options, code int, ok bool) {
	fs := flag.NewFlagSet("scraper", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&opts.seeds, "seeds", "", `where to start: empty = the Wikipedia articles for the searches in the search log that found nothing; "builtin" = the hand-picked list built into the binary; anything else = a file with one URL per line (# starts a comment)`)
	fs.IntVar(&opts.maxPages, "max-pages", 100, "most URLs to look at in total, stored or skipped")
	fs.IntVar(&opts.depth, "depth", 0, "0 = only the start pages, 1 = also the links found on them")
	fs.DurationVar(&opts.delay, "delay", time.Second, "least time between two requests to the same host (a longer Crawl-delay in robots.txt wins)")
	fs.BoolVar(&opts.dryRun, "dry-run", false, "fetch and extract, print title, language and length, but do not write to the database")
	fs.IntVar(&opts.days, "days", 30, "with no -seeds: look at the searches of the last this many days")
	fs.IntVar(&opts.minSearches, "min-searches", 2, "with no -seeds: only searches made at least this many times")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return opts, 0, false
		}
		return opts, 2, false
	}
	if opts.maxPages < 1 || opts.depth < 0 || opts.delay < 0 || opts.days < 1 || opts.minSearches < 1 {
		_, _ = fmt.Fprintln(stderr, "scraper: -max-pages, -days and -min-searches must be at least 1, -depth and -delay must not be negative")
		return opts, 2, false
	}
	return opts, 0, true
}

// run is main with its inputs passed in, so tests can call it. It returns the exit code.
func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	opts, code, ok := parseOptions(args, stderr)
	if !ok {
		return code
	}

	// Storing pages needs the database, and so does reading the search log (also in a dry run)
	var conn *sql.DB
	if !opts.dryRun || opts.seeds == "" {
		c, err := openDB(ctx, getenv("DATABASE_URL"))
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "scraper: %v\n", err)
			return 1
		}
		defer c.Close() //nolint:errcheck // the process is ending
		conn = c
	}

	seeds, err := chooseSeeds(ctx, opts, conn, stdout)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "scraper: %v\n", err)
		return 1
	}
	if len(seeds) == 0 {
		_, _ = fmt.Fprintln(stdout, "nothing to fetch")
		return 0
	}

	var store pageStore = dryRunStore{}
	if !opts.dryRun {
		store = &sqlStore{db: conn}
	}
	c := &crawler{
		fetcher:  newFetcher(opts.delay),
		store:    store,
		maxPages: opts.maxPages,
		maxDepth: opts.depth,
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

// chooseSeeds returns the URLs to start from: with no -seeds, the articles guessed from the
// searches that found nothing; with -seeds builtin, the hand-picked list; otherwise the file.
func chooseSeeds(ctx context.Context, opts options, db *sql.DB, out io.Writer) ([]string, error) {
	switch opts.seeds {
	case "":
		return seedsFromSearchLog(ctx, db, opts, out)
	case builtinSeeds:
		return parseSeedList(defaultSeeds)
	default:
		data, err := os.ReadFile(opts.seeds)
		if err != nil {
			return nil, fmt.Errorf("read seeds: %w", err)
		}
		return parseSeedList(string(data))
	}
}

func parseSeedList(text string) ([]string, error) {
	seeds, err := parseSeeds(text)
	if err != nil {
		return nil, fmt.Errorf("invalid seeds: %w", err)
	}
	return seeds, nil
}

// seedsFromSearchLog guesses an article for each search that found nothing, and prints what it
// chose, so the run's log shows why each page was fetched.
func seedsFromSearchLog(ctx context.Context, db *sql.DB, opts options, out io.Writer) ([]string, error) {
	searches, err := emptySearches(ctx, db, opts.days, opts.minSearches)
	if err != nil {
		return nil, err
	}
	guesses := guessArticles(searches, opts.maxPages)
	_, _ = fmt.Fprintf(out, "search log: %d searches found nothing in the last %d days (made at least %d times, still no page); %d of them tried as Wikipedia titles\n",
		len(searches), opts.days, opts.minSearches, len(guesses))
	seeds := make([]string, 0, len(guesses))
	for _, g := range guesses {
		_, _ = fmt.Fprintf(out, "guess    %q (%d searches) -> %s\n", g.search.query, g.search.searches, g.url)
		seeds = append(seeds, g.url)
	}
	return seeds, nil
}

// openDB connects to the PostgreSQL database in dsn. The scraper does one thing at a time, so
// it needs one connection.
func openDB(ctx context.Context, dsn string) (*sql.DB, error) {
	if dsn == "" {
		return nil, errors.New("DATABASE_URL is not set (it is needed to store pages, and to read the search log when -seeds is not given)")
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
