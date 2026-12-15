# Scraper

A crawler that fetches web pages and stores them in the `pages` table, so the search engine can
find them (assignment "Let them search"). It decides what to fetch from the search log: every
night it takes the searches that found nothing and fetches the Wikipedia articles for them. So
the loop "users search → we log it → we scrape what was missing → the search finds it" runs
without anyone in it.

## What it does

`backend/cmd/scraper` is a separate command, built into the same Docker image as the app. One run:

1. Chooses the start pages. By default from the search log (`search_log`, see
   [search_logging.md](search_logging.md)): the Wikipedia articles for the searches that found
   nothing ([how](#how-it-chooses-pages-by-itself)). With `-seeds builtin` it uses instead the
   46 pages we picked by hand on 2026-12-15 ([`seeds.txt`](../../backend/cmd/scraper/seeds.txt),
   built into the binary), and with `-seeds <file>` a list of URLs in a file.
2. For every URL, in this order: checks `robots.txt` of the host, fetches the page, extracts
   language, title and text, and saves it.
3. With `-depth 1` it also follows the links it found on the start pages.
4. Prints one line per URL (stored new, updated, or skipped with the reason) and a summary:
   fetched, inserted, updated, skipped per reason, duration.

| Flag | Default | Meaning |
|---|---|---|
| `-seeds` | (empty) | Empty: choose from the search log. `builtin`: the hand-picked list. Anything else: a file with one URL per line, `#` starts a comment |
| `-days` | 30 | With no `-seeds`: look at the searches of the last this many days |
| `-min-searches` | 2 | With no `-seeds`: only searches made at least this many times (one-off typos are left out) |
| `-max-pages` | 100 | Most URLs to look at in total, stored or skipped |
| `-depth` | 0 | 0 = only the start pages, 1 = also the links found on them |
| `-delay` | 1s | Least time between two requests to the same host |
| `-dry-run` | off | Fetch and extract, print title, language and length, write nothing |

The database is read from `DATABASE_URL`. It is needed to store pages, and to read the search log,
so only `-dry-run` together with `-seeds` runs without it. The scraper exits with a non-zero code
if the database cannot be reached or the seeds file is invalid.

What is extracted from a page:

| Field | Taken from |
|---|---|
| language | `<html lang>`: `da...` becomes `da`, `en...` becomes `en`. Any other language, or none, skips the page |
| title | `#firstHeading` or the first `<h1>`, else `<title>` |
| content | The paragraphs, `h2`, `h3` and list items inside `#mw-content-text`, else `<main>`, `<article>` or `<body>`. Scripts, styles, navigation, footers, tables, footnote markers, reference lists and navigation boxes are left out. Pages with less than 200 characters are skipped; the text is cut at 250,000 characters, which is all the full-text index reads anyway |
| url | The final URL, after redirects |

A Wikipedia disambiguation page ("Stadion may refer to: ...", marked by MediaWiki with
`<meta property="mw:PageProp/disambiguation">`) is skipped: it lists other pages instead of
answering a search.

## How it chooses pages by itself

1. It reads the searches of the last 30 days (`-days`) from `search_log` that found nothing, in
   English, made at least twice (`-min-searches`), most frequent first. A search that now
   matches a page (because a page was added since) is left out, so the same search is not
   fetched again.
2. For each, it guesses the English Wikipedia article: the words with a capital first letter,
   joined by `_`. `premier league` becomes `https://en.wikipedia.org/wiki/Premier_League`.
   Wikipedia redirects other spellings (`Disney_Plus` gives the article "Disney+"). Searches of
   more than four words, questions, and searches with no letters are not guessed: they are
   sentences, not titles.
3. Each guess goes through the normal crawl: robots.txt, fetch, extract, store. A guess that
   misses is skipped as "not found (404)", a disambiguation page as "disambiguation page".
4. It prints every guess with the search and how often it was made, so the run's log shows why
   each page was fetched.

Only English: the simulator never sends a `language`, so the API answers in English and an
English page is what it can find.

### Why guess the title and not use Wikipedia's search

Wikipedia has a search API, which would find a page for almost every search. But it is under
`/w/` and `/api/`, which Wikipedia's robots.txt closes to crawlers (its own comment: friendly
bots are welcome on article pages, not on dynamically generated pages). The API is meant for
programs, under Wikimedia's API rules, so using it would not be wrong, but this scraper promises
to follow robots.txt for every request. Guessing the title only ever asks for article pages under
`/wiki/`, which robots.txt allows.

We measured both on the 40 most frequent English searches that found nothing (2026-12-15):

| | Article found | Wrong page | Nothing |
|---|---|---|---|
| Title guess | 9 | 0 (2 disambiguation pages, skipped) | 29 |
| Wikipedia's search API, first hit | about 15 | about 20: "find my audio twin" → Twin Peaks, "sygdom" → I Swear (film), "what is the best programming language for ethical hacking?" → Claude (AI), "livescore" → 2026–27 Ghana Premier League | 1 |

A wrong page is worse than none: it shows up as a search result for words it does not answer.
The title guess finds fewer pages, but every page it finds is the one the search named.

### What it achieves

Measured in a local copy of production as it was before the scraper (the 51 legacy pages and
the 2,167 searches the simulator made, put into `search_log`), then the scraper in automatic
mode against the real Wikipedia, then every search replayed against the app:

| | Searches that found nothing |
|---|---|
| Before (51 legacy pages) | 59% |
| Automatic mode: 30 guesses, 11 articles stored, 30 seconds | 44% |
| Automatic mode with the any-word fallback (#179) | **10%** (3% of the different searches) |
| For comparison: the hand-picked list with the fallback | 8% (2%) |

The hand-picked list does a little better because a person can also choose pages for questions
("what is the best programming language for cloud computing?") and match fixtures ("aston villa
- everton"). But it is only as good as the day it was made, and the automatic mode keeps up with
the searches without anyone redoing the analysis.

## The first list, picked by hand

The simulator's searches are the only real demand data we have. The nginx access log on the VM
holds 2,167 searches over 6 days (up to 2026-12-15). **59% of them found nothing**, because the
`pages` table only had the 51 legacy articles. The seeds are pages that answer the most frequent
searches that found nothing. We chose them by hand, once (2026-12-15), from that log, before
the search log existed. The list stays in the binary as `-seeds builtin`, for a first run while
the search log is still empty.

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
go run ./cmd/scraper -seeds builtin -dry-run -max-pages 5
```

Locally, into the compose database (`docker compose up -d db migrate` first). Without `-seeds`
it reads the local search log, so search a few times in the local app first:

```bash
cd backend
export DATABASE_URL='postgresql://postgres:postgres@127.0.0.1:15432/postgres?sslmode=disable'
go run ./cmd/scraper -dry-run        # which articles it would fetch, nothing is written
go run ./cmd/scraper                 # fetch and store them
```

On the VM, from any directory (the script changes to `/srv/whoknows`). It runs the image of the
running app, so it needs no source code and no build:

```bash
bash scripts/run-scraper.sh -dry-run           # which articles it would fetch
bash scripts/run-scraper.sh                    # fetch the articles for the searches that found nothing
bash scripts/run-scraper.sh -seeds builtin     # the hand-picked list (a first run on an empty search log)
```

Every night the workflow [`scrape.yaml`](../../.github/workflows/scrape.yaml) does the second
line for you (04:30 UTC, after the database backup), and it can be started by hand under
Actions → Scrape → Run workflow. Each run's output, with every guess and why it was made, is in
the workflow's log. While the VM is paused, turn the schedule off with
`gh workflow disable scrape.yaml` (and `enable` when the VM runs again), or it fails every night.

Running it again is safe: a page that is already stored is updated, not duplicated.
`docker compose up` never starts the scraper, because its service is in the `tools` profile.

## Where it runs and why

On the VM, as a container that is started for one run and removed when it ends
(`docker compose run --rm scraper`). It is not a permanent service. A scheduled GitHub Actions
workflow starts it every night over SSH, the same way the deploy reaches the VM.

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
| Run the scraper on a GitHub runner | The runner would need the database reachable from the internet, or an SSH tunnel with the VM's key. Today the database port is only open on localhost. So the workflow only starts it on the VM |
| A cron job on the VM (as the database backup is) | Works, but a cron job's output is only on the VM, and a failure goes unnoticed. In GitHub Actions every run's log is kept, a failed run shows in red and e-mails the person who scheduled it, the schedule is in the repository and changes through a reviewed PR, and anyone in the group can start a run with a button |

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

- One goroutine, one request at a time. Fine for 50 pages a night (under a minute at one
  request per second), too slow for millions.
- No sitemap support: pages are found from the start pages and their links only.
- No JavaScript rendering: a page that builds its text in the browser gives too little text and
  is skipped.
- Only UTF-8 pages in Danish or English are stored.
- The automatic mode only finds a page when the search is an article title. Questions, match
  fixtures ("aston villa - everton") and Danish words (on English Wikipedia) stay without a
  page. A search that is not an article is guessed again every night until it drops out of the
  last 30 days: one request each, at most 50 a night.
- It learns nothing while nobody searches: the search log only fills while the site has users,
  so between the semester and the exam simulation it has nothing new to fetch.
- Titles must be unique in `pages`. A page whose title is already used by another URL (for
  example one of the 51 legacy articles) is skipped with the reason "title already used".
- Link following only keeps links on the same host, without query string, and without a colon in
  the path (this leaves out Wikipedia's `File:`, `Special:` and `Help:` pages).
