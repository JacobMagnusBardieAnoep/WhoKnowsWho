# Full-text search

How search works since issue #83, what changed for the user, and what it did to the timings.

## How it works

Before, a search was `title ILIKE '%q%' OR content ILIKE '%q%'`: PostgreSQL read the full text
of every page and looked for the typed characters anywhere in it.

Now every page has a `search_vector` column
([migration](../../migrations/20261208150000_pages_full_text_search.sql)). It holds the words of
the title and the content in normalised form: lower case, reduced to their stem and without
stop words. `The Languages were compiled` is stored as `'compil':4 'languag':2`. PostgreSQL
fills the column in itself whenever a page is inserted or changed. A GIN index on the column
goes from a word to the pages that contain it.

`searchPages` in [`backend/queries.go`](../../backend/queries.go) turns what the user typed into
a query with `websearch_to_tsquery`, matches it against `search_vector` and orders the result
with `ts_rank`. Words from the title weigh more than words from the content, so a page about
the search word comes before a page that only mentions it.

The text search configuration follows the page's language: `danish` for `da`, otherwise
`english`.

Two limits keep odd input from becoming an error. Only the first 250,000 characters of a page
are indexed, because PostgreSQL refuses a `search_vector` over 1 MB and the page could not be
saved at all (the largest page today has 58,000 characters). And a search is cut after 1,000
characters, with NUL bytes and invalid UTF-8 removed, because PostgreSQL rejects those.

## What changed for the user

| | `ILIKE` (before) | Full-text search (now) |
|---|---|---|
| Start of a word (`lang`) | Finds "language" | Finds it, but only when no page has the word `lang` itself |
| Middle or end of a word (`script`) | Finds "JavaScript" | Does not find it |
| Other form of the word (`languages`) | Does not find "language" | Finds it, through the stem |
| Several words (`functional programming`) | Only pages with exactly that text | Pages that have both words, anywhere; if none has both, pages with either (#178) |
| Exact wording | Always | With quotes: `"functional programming"` |
| Either word, or without a word | Not possible | `java or python`, `java -applet` |
| Words like "the", "is" | Match almost every page | Ignored; a search with only such words finds nothing |
| Order of the results | The order the pages were added | Best match first |
| Empty search box | Lists the pages | Lists the pages (unchanged) |

The start of a word is a second attempt, made only when the first one finds nothing: the typed
words are then searched as `lang:*`, "a word starting with lang". Doing that for every search
would make results worse, because `go` would also return every page with "good" or "google" in
it. The second attempt is skipped when the search uses quotes, a minus or `or`.

What gets lost is finding the middle or the end of a word. If that is missed, a trigram index
(`pg_trgm`) is the way to make `ILIKE` itself fast.

## Timings

Measured locally on 2026-12-08 with the 51 seed pages (953 kB of text), 30 requests per search
word against `/api/search`:

| Search | Before, median | After, median |
|---|---|---|
| `python` | 16.6 ms | 5.2 ms |
| `javascript` | 15.4 ms | 3.4 ms |
| `java` | 15.7 ms | 6.0 ms |
| `language` | 16.0 ms | 3.9 ms |
| a word that is not there | 15.7 ms | 3.6 ms (first attempt only) |

In the database alone (`EXPLAIN ANALYZE`, search word `javascript`): 15.6 ms before, 2.0 ms
after.

With only 51 pages PostgreSQL does not use the GIN index yet. It still reads every row, which
is cheaper for a table this small; the gain comes from comparing stored words instead of
scanning the text. Forced to use the index, the same query takes 0.75 ms. The index starts to
pay off as the number of pages grows, which is the plan with scraping (issue #129): the `ILIKE`
search gets slower with every page added, the index lookup hardly does.

Cost: the column takes 645 kB and the index 760 kB, next to 953 kB of page text.

On production (2026-12-08, before this change) a search from outside took about 0.08 s against
0.06 s for the front page, so the query cost roughly 20 ms there as well. The app's own
metrics showed 0.2 s on average with a 95th percentile near 1 s; those slow requests came from
the VM being short of memory, which this change does not fix.

## Any of the words, and the dash (#178)

Replaying the simulator's logged searches (see [`search_logging.md`](../search/search_logging.md))
showed two causes of empty results that were in the search, not in the data:

- `lyngby - fc nordsjælland` was read as "lyngby, nordsjælland, **without** fc", because
  `websearch_to_tsquery` treats a dash before a word as "leave this word out", also when there is
  a space between them. The simulator sends many match queries in the form `team - team`.
  A dash with spaces on both sides is now dropped before the search; `java -applet` still
  leaves out "applet".
- Every word had to match. `premier league kampe` found nothing, because no page has the Danish
  word "kampe", although several are about the Premier League.

`searchPages` now makes a third attempt when the first two (all the words, then words that start
with the typed words) find nothing: pages with **any** of the words, those with the most of them
first (`ts_rank`). It is skipped when the search uses quotes, a minus or `or`, because those ask
for something precise and loosening them would return what the user excluded.

The words for the third attempt come from `plainto_tsquery`, with its `&` (and) swapped for `|`
(or). That normalises the words exactly like the first attempt and keeps a token like `b.t.`
whole; splitting the text on punctuation instead would search for the letters `b` and `t`.

### Effect on the logged searches

Measured locally on 2026-12-15: the 2,167 searches from the VM's nginx log (6 days), replayed
against `/api/search`. "Scraped pages" is the 51 legacy pages plus the 43 pages from a scraper
run (#129).

| Searches that found nothing | 51 legacy pages | With scraped pages |
|---|---|---|
| Search before #178 | 59% (production) | 32% |
| With #178 | 18% | 8% |

What is still empty: Danish words that only Danish pages have (`kollision`, `sygdom`: a search
without `language` looks at English pages only), `livescore` (no page), `ekstrabladet` (the page
spells it "Ekstra Bladet"), typos and junk such as `!=!=!=`.

### The cost: weaker results for searches we have no page for

A search that matches nothing well now shows pages that share one common word with it:

| Search | First results |
|---|---|
| `premier league kampe` | Premier League, Aston Villa F.C., Fulham F.C. |
| `tottenham - fulham` | Premier League, Fulham F.C., Aston Villa F.C. |
| `What is the best programming language for a Datamatiker student?` | IDL, Comparison of programming languages, Dart |
| `han hun og drømmeslottet` | TeX, Lyngby Boldklub, FC Nordsjælland |
| `den store julefortælling` | Computer security, Apache Hadoop, Internet of things |

We accept that: the pages with the most matching words come first, so a good match is never
pushed down, and a weak result list is more useful than an empty page. Requiring at least half
the words to match would cut most of the noise, but needs a per-page word count that does not
use the index.

Time: every search stayed under 10 ms (median, 25 requests) locally with 94 pages, also the ones
that now make three attempts. On a much larger table, the third attempt is the expensive one:
a common word such as "best" matches many pages, and all of them are ranked before the first 50
are returned.

