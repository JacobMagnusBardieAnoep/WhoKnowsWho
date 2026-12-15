# Scraper

A crawler that fetches selected web pages and stores them in the `pages` table, so the search
engine can find them (assignment "Let them search").

## What it does

`backend/cmd/scraper` is a separate command, built into the same Docker image as the app. One run:

1. Reads the seed URLs from [`seeds.txt`](../../backend/cmd/scraper/seeds.txt) (46 pages, built
   into the binary) or from the file given with `-seeds`.
2. For every URL, in this order: checks `robots.txt` of the host, fetches the page, extracts
   language, title and text, and saves it.
3. With `-depth 1` it also follows the links it found on the seed pages.
4. Prints one line per URL (stored new, updated, or skipped with the reason) and a summary:
   fetched, inserted, updated, skipped per reason, duration.

| Flag | Default | Meaning |
|---|---|---|
| `-seeds` | built-in list | File with one URL per line, `#` starts a comment |
| `-max-pages` | 100 | Most URLs to look at in total, stored or skipped |
| `-depth` | 0 | 0 = only the seeds, 1 = the seeds and the links found on them |
| `-delay` | 1s | Least time between two requests to the same host |
| `-dry-run` | off | Fetch and extract, print title, language and length, write nothing |

The database is read from `DATABASE_URL` (not needed with `-dry-run`). The scraper exits with a
non-zero code if the database cannot be reached or the seeds file is invalid.

What is extracted from a page:

| Field | Taken from |
|---|---|
| language | `<html lang>`: `da...` becomes `da`, `en...` becomes `en`. Any other language, or none, skips the page |
| title | `#firstHeading` or the first `<h1>`, else `<title>` |
| content | The paragraphs, `h2`, `h3` and list items inside `#mw-content-text`, else `<main>`, `<article>` or `<body>`. Scripts, styles, navigation, footers, tables, footnote markers, reference lists and navigation boxes are left out. Pages with less than 200 characters are skipped; the text is cut at 250,000 characters, which is all the full-text index reads anyway |
| url | The final URL, after redirects |

## Which pages and why

The simulator's searches are the only real demand data we have. The nginx access log on the VM
holds 2,167 searches over 6 days (up to 2026-12-15). **59% of them found nothing**, because the
`pages` table only had the 51 legacy articles. The seeds are pages that answer the most frequent
searches that found nothing. **We chose them by hand, once (2026-12-15), from that log**: the
scraper itself does not know what people search, it fetches the list it is given. See
"Limitations" for what it would take to let the scraper choose.

| Searches in the log | Seeds |
|---|---|
| Football: "lyngby - fc nordsjælland", "premier league", "premier league kampe", "la liga", "aston villa - everton", "tottenham - fulham", "stadion" | The clubs, leagues and Stadium on English Wikipedia (9). "livescore" has no article |
| Danish news and people: "b.t. nyheder", "ekstrabladet", "anja andersen", "helle thomsen", "anders holch povlsen", "simone biles", "disney plus", "skeleton" | The matching English Wikipedia articles (8) |
| Danish words with no good English page: "sygdom", "kollision", "stadion", "den store julefortælling" | Danish Wikipedia articles (4) |
| "python" and "java", the two most frequent searches: they found pages that mention the language, but none about it | Python and Java on English Wikipedia (2) |
| "What is the best programming language for X?" and the topics around it (security, data, cloud, mobile, games) | Programming and computing articles (23). Cryptography and Solidity are left out: the legacy pages already have those titles |

Why mostly English Wikipedia: the simulator never sends a `language` parameter, and the API
defaults to `en`. A Danish page is therefore only found by searches that ask for `language=da`,
so Danish pages are limited to words that have no useful English article.

Wikipedia is a good source for this assignment: it allows crawlers that follow its robots.txt
and rate limits, the pages are static HTML, and the articles are about the same kind of topics
the simulator searches for.

## Politeness and legality

| Rule | How the scraper follows it |
|---|---|
| robots.txt | Fetched once per host and cached, parsed as in [RFC 9309](https://www.rfc-editor.org/rfc/rfc9309): the group for `WhoKnowsBot`, else the `*` group; `Allow` and `Disallow` with the longest match winning (`Allow` wins a tie), `*` and `$` in patterns. Checked before every fetch, and again on a redirect |
| robots.txt not available | A 4xx answer means no rules, everything is allowed. A 5xx answer or a network error means the host is skipped for the whole run |
| Rate | At most one request per second to a host (`-delay`), or the `Crawl-delay` of the host's robots.txt if that is longer. One request at a time |
| Identity | Every request, robots.txt included, sends `User-Agent: WhoKnowsBot/1.0 (+https://github.com/JacobMagnusBardieAnoep/WhoKnowsWho)`, so a site owner can find out who we are |
| Load | Pages over 5 MB are cut off; the timeout is 15 seconds; only `200` responses with `text/html` are used; a redirect to another host is not followed |
| Licence | Wikipedia text is CC BY-SA. Every `pages` row keeps the URL of its source article, and search results link to it, which gives the attribution the licence asks for |

The scraper only collects public pages for the purpose of search, keeps the link to the source,
and stops where robots.txt says so.

## How to run

Locally, without a database (nothing is written, this is the safe first try):

```bash
cd backend
go run ./cmd/scraper -dry-run -max-pages 5
```

Locally, into the compose database (`docker compose up -d db migrate` first):

```bash
cd backend
DATABASE_URL='postgresql://postgres:postgres@127.0.0.1:15432/postgres?sslmode=disable' \
  go run ./cmd/scraper -max-pages 20 -depth 1
```

On the VM, from any directory (the script changes to `/srv/whoknows`). It runs the image of the
running app, so it needs no source code and no build:

```bash
bash scripts/run-scraper.sh -dry-run
bash scripts/run-scraper.sh                          # the 46 seed pages
bash scripts/run-scraper.sh -max-pages 50 -depth 1   # seeds plus links on them, 50 pages at most
```

Running it again is safe: a page that is already stored is updated, not duplicated.
`docker compose up` never starts the scraper, because its service is in the `tools` profile.

## Where it runs and why

On demand, on the VM, as a container that is started for one run and removed when it ends
(`docker compose run --rm scraper`). It is not a permanent service.

The VM has 887 MB of RAM, with about 320 MB free while the app, PostgreSQL, nginx, Prometheus
and Grafana run. A permanent crawler would take memory all the time for work that takes
minutes. The scraper holds one page at a time (at most 5 MB, a few tens of MB once parsed), at
most `-max-pages` URLs in its queue, and one database connection. When it ends, the memory is
free again. Measured on 2026-12-15 (built binary, all seeds into a local database): 36 MB at
most, 47 pages in 46 seconds. `compose.yaml` caps the container at 128 MB.

| Alternative | Why not |
|---|---|
| Run it on a laptop against the production database through an SSH tunnel | Needs a person with the SSH key and an open tunnel every time, and the production database credentials on a personal machine. The VM already has both |
| A separate VM for crawling | Costs money and one more machine to patch, for a job that runs for a few minutes |
| A scheduled GitHub Action | The runner would need the database reachable from the internet, or an SSH tunnel with the VM's key. Today the database port is only open on localhost |

## Scalability

- **Separate process.** The crawler is not part of the web app, so crawling never slows down
  searches. It has its own connection, and its failure cannot take the site down.
- **Idempotent.** Pages are written with `INSERT ... ON CONFLICT (url) DO UPDATE`. A rerun
  refreshes the pages instead of duplicating them, so the same command works for the first
  load and for keeping the pages up to date.
- **Bounded.** Memory and run time are limited by `-max-pages`, `-depth` and the 5 MB limit,
  not by the size of the web.
- **Search stays fast as the table grows.** The `search_vector` column is indexed with GIN
  ([`migrations/20261208150000_pages_full_text_search.sql`](../../migrations/20261208150000_pages_full_text_search.sql)),
  so a search goes from a word to the pages that contain it and does not read every page.

How it would scale further, if the number of pages had to grow by orders of magnitude:

1. A `crawl_queue` table (URL, depth, state, next fetch time) replaces the in-memory queue, so
   a run can be stopped and resumed and the work can be shared.
2. Several workers take URLs from the queue (`SELECT ... FOR UPDATE SKIP LOCKED`). The
   politeness stays central: the time of the last request per host is kept in the database,
   so more workers do not mean more requests per second to one site.
3. A cron schedule runs the refresh, the oldest pages first.

## Limitations

- One goroutine, one request at a time. Fine for 46 pages (a minute or two at one request per
  second per host), too slow for millions.
- No sitemap support: pages are found from the seeds and their links only.
- No JavaScript rendering: a page that builds its text in the browser gives too little text and
  is skipped.
- Only UTF-8 pages in Danish or English are stored.
- The seed list is a one-off, hand-made choice. When the searches change, someone has to look
  at the searches that found nothing again (`scripts/search-stats.sql` once search logging, #175,
  is live) and update `seeds.txt`. Letting the scraper do this itself means turning a search into
  a page URL, and the obvious tool, Wikipedia's search API, sits under `/w/` and `/api/`, which
  its robots.txt closes to crawlers (the API is meant for programs under Wikimedia's own API
  rules, but this scraper promises to follow robots.txt for every request). Guessing the article
  from the words (`premier league` → `/wiki/Premier_League`) is allowed but often misses or lands
  on a disambiguation page.
- Titles must be unique in `pages`. A page whose title is already used by another URL (for
  example one of the 51 legacy articles) is skipped with the reason "title already used".
- Link following only keeps links on the same host, without query string, and without a colon in
  the path (this leaves out Wikipedia's `File:`, `Special:` and `Help:` pages).
