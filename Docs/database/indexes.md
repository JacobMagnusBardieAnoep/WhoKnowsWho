# Indexes

Which indexes the database has, which query each one serves, and why there is no index on
`pages(language)` (issue #126). Measured on 2026-12-15.

## The indexes we have

| Index | Made by | Serves |
|---|---|---|
| `users_pkey` (id) | `PRIMARY KEY` | Finding the user of a session |
| `users_username_key` | `UNIQUE` on `username` | Login: `WHERE username = $1` |
| `users_email_key` | `UNIQUE` on `email` | Registering: refusing an e-mail that is already used |
| `pages_pkey` (id) | `PRIMARY KEY` | The empty search, which lists pages `ORDER BY id` |
| `pages_title_key`, `pages_url_key` | `UNIQUE` | Seeding and the scraper: no page twice |
| `pages_search_vector_idx` (GIN) | [migration](../../migrations/20261208150000_pages_full_text_search.sql) | Every search: from a word to the pages that contain it |
| `search_log_searched_at_idx` | [migration](../../migrations/20261215100000_search_log.sql) (#128) | The search statistics, which only read the last few days |

A `UNIQUE` constraint creates its index by itself, so the lookups by username, e-mail, title and
URL were indexed from the first migration without anyone writing `CREATE INDEX`.

## How much the GIN index saves

With the 51 legacy pages PostgreSQL does not use the index: reading every row of a table that
small is cheaper. To see what happens as the scraper adds pages, we filled a throwaway local
database with **47,000 pages**: the 94 pages we had (51 legacy, 43 scraped), each copied 500
times as a different 5,000-character slice. Table 391 MB, GIN index 38 MB.
`EXPLAIN ANALYZE`, warm cache, the same query the app runs:

| Search | With the GIN index | Without it (sequential scan) | `ILIKE`, the search before #169 |
|---|---|---|---|
| `premier league` (2,517 pages match) | 52 ms | 790 ms | 75 ms, but unranked: it stops at the first 50 matches it reads |
| `nordsjælland` (500 pages match) | 12 ms | | |
| A word no page has | 0.3 ms | | 3,700 ms: it must read every page to be sure |

The index lookup itself takes under 1 ms in every case. The rest of the 52 ms is fetching the
2,517 matching rows and scoring them with `ts_rank` to find the best 50. So for a common word
the cost grows with the number of pages that match, not with the size of the table, and that
is what would need work next (for example the RUM index extension, which can return pages
already in rank order).

## Why no index on `pages(language)`

Every search filters on `language`, so an index there looks obvious. We created one on the
47,000-page copy and PostgreSQL did not use it:

- In a search, the GIN index has already narrowed the pages down to the ones with the words.
  Checking `language` on those few rows is cheaper than combining a second index.
- `language` has two values, and almost every page is `en`. An index that answers "all pages
  in English" points at nearly the whole table, so reading the table is just as fast.
- The empty search (`WHERE language = $1 ORDER BY id LIMIT 50`) walks the primary key in id
  order and stops after 50 matching rows: about 1 ms, with or without the language index.

An unused index still costs: it is updated on every insert and takes disk space. So we left it
out. If Danish pages ever became a large share, a partial GIN index per language
(`... WHERE language = 'da'`) would be the index to try, not a B-tree on `language`.

## How it was measured

```sql
-- in a throwaway database with the migrations applied and the 94 pages in a table src
INSERT INTO pages (title, url, content, language)
SELECT s.title || ' #' || g, 'https://example.com/' || md5(s.title) || '/' || g,
       substr(s.content, 1 + (g * 997) % greatest(length(s.content) - 5000, 1), 5000), s.language
  FROM src s, generate_series(1, 500) g;
ANALYZE pages;

EXPLAIN (ANALYZE, COSTS OFF)
SELECT title FROM pages, websearch_to_tsquery('english', 'premier league') q
 WHERE language = 'en' AND search_vector @@ q
 ORDER BY ts_rank(search_vector, q) DESC, id LIMIT 50;

-- "without the index": the same query after
SET enable_bitmapscan = off; SET enable_indexscan = off;
```
