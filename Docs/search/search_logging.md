# Search logging

Every search the site answers is stored as one row in the `search_log` table, so we can see what
users look for and which searches find nothing. That list decides what the scraper fetches
([#129](https://github.com/JacobMagnusBardieAnoep/WhoKnowsWho/issues/129)).

## What is stored

| Column | Example | Note |
|---|---|---|
| `searched_at` | `2026-12-15 10:02:11+00` | |
| `query` | `premier league` | As typed, cut to 1000 characters like the search itself |
| `language` | `en` | `en` when the request has no `language` (the simulator never sends one) |
| `result_count` | `0` | How many results the user got, at most 50 |
| `source` | `page` or `api` | `page` is the search page (`GET /?q=`), `api` is `GET /api/search` |

Not stored: IP address, user, session, browser. The log says what was searched, not who searched,
so it holds no personal data unless someone types it into the search box. The app's Prometheus
counter `whoknows_searches_total` already counts searches with and without results; the log adds
*what* was searched, which a metric can't hold (every different query would become its own time
series).

Searches that fail with a database error are not logged, because a count of 0 would then say
"nothing found" about a search that never ran. A request without `q` to `/api/search` (422) is
not logged either. If writing the row fails, the search still answers and the error goes to the
app log.

The row is written before the response is sent. One `INSERT` took 1–6 ms locally (most of it
is the commit waiting for the disk), against about 70 ms for a whole search request from
outside. A background queue would hide those milliseconds but lose rows on a crash and add code;
at our traffic (about 360 searches a day) that is not worth it.

## Reading the log

[`scripts/search-stats.sql`](../../scripts/search-stats.sql) prints the number of searches and
the share that found nothing, the most frequent searches, and the most frequent searches that
found nothing. It only reads.

```bash
# Locally
docker compose exec -T db psql -U postgres -X -q < scripts/search-stats.sql

# Production, from your own machine (the last 30 days instead of 7)
ssh <vm> 'cd /srv/whoknows && ENV_FILE=.env docker compose exec -T db psql -U postgres -X -q -v days=30' < scripts/search-stats.sql
```

`ENV_FILE=.env` is needed on the VM because `compose.yaml` otherwise looks for `backend/.env`,
which only exists on a developer machine.

## Size

About 360 searches a day at roughly 100 bytes a row is under 15 MB a year, so there is no
clean-up job. The table is in the database backup like everything else in the database.

## Before the log existed

Before this table, the only record of searches was the nginx access log on the VM. On
2026-12-15 we counted the searches in it (the 6 days since nginx last restarted) and ran each
query against the live site:

| | Searches | Distinct queries |
|---|---|---|
| Total | 2,167 | 978 |
| Found nothing | 1,274 (59%) | 438 (45%) |

The simulator sends `GET /?q=...` and `GET /api/search?q=...` without a `language`, so every
search was in English. The most frequent ones that found nothing were Danish sports and news
topics (`lyngby - fc nordsjælland`, `premier league`, `b.t. nyheder`, `simone biles`) and
questions such as `What is the best programming language for blockchain?`. Our 51 pages are
archived Wikipedia articles about programming languages, so the scraper starts with those topics.

How it was counted (on the VM, then a loop over the queries with `curl`):

```bash
docker logs whoknows-nginx-1 2>/dev/null | grep -oE "GET /(api/search|search|)\?[^ ]*" \
  | grep -oE "[?&]q=[^& ]*" | sed "s/^.q=//" | sort | uniq -c | sort -rn
```
