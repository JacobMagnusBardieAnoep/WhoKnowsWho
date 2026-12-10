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
| Several words (`functional programming`) | Only pages with exactly that text | Pages that have both words, anywhere |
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
