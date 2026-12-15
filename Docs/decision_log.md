# Decision log: the December changes

One page with what was decided and measured on 2026-12-15, and where the details are. Each row
links the PR that holds the change; a decision counts once its PR is merged.

## Measurements

| What | Number | How | Details |
|---|---|---|---|
| Searches in the VM's nginx log (6 days to 2026-12-15) | 2,167 searches, 978 different queries | `docker logs` on the nginx container, `q=` parameters counted | [search_logging.md](search/search_logging.md) |
| Searches that found nothing, legacy pages, search before #179 | **59%** (45% of different queries) | Every logged query replayed against the live `/api/search` | same |
| ... with the scraped pages (#177) | 32% | Replayed locally against a database with the scraper's pages | [full_text_search.md](database/full_text_search.md) |
| ... with the any-word fallback (#179), legacy pages only | 18% | same | same |
| ... with both | **8%** (2% of different queries) | same | same |
| How the simulator searches | `GET /?q=` 1,758 times, `GET /api/search?q=` 457, never with `language` | nginx log | [scraper.md](search/scraper.md) |
| Scraper run, all seeds | 47 pages in 46 s, at most 36 MB RAM; later 46 seeds, all extracted | Built binary into a local database, `/usr/bin/time` | [scraper.md](search/scraper.md) |
| Search with the GIN index, 47,000 pages | 52 ms (`premier league`), 0.3 ms (word not found) | `EXPLAIN ANALYZE` on a local copy | [indexes.md](database/indexes.md) |
| Same without the index / with the old `ILIKE` | 790 ms / 3,700 ms (word not found) | same | same |
| Writing one `search_log` row | 1–6 ms | `\timing` in psql, local | [search_logging.md](search/search_logging.md) |
| Lighthouse accessibility, before → after | 75–88 → 100 on all six pages | Lighthouse 12, live before, local after | PR #181 |
| Lighthouse best practices, before → after | 89–93 → 100 | same | PR #181 |
| Security headers before | none (no HSTS, CSP, nosniff, framing protection) | `curl -I` on the live site | [hardening.md](security/hardening.md) |
| VM (2026-12-15) | Standard_B2ats_v2, AlmaLinux 9.8, 2 vCPU, 887 MB RAM, 2 GB swap (516 MB used), disk 16% of 63 GB | `free`, `swapon`, `df` over ssh | [prometheus_grafana.md](monitoring/prometheus_grafana.md) |
| Memory per container | Grafana 189 MB, Prometheus 29 MB, PostgreSQL 20 MB, app 13 MB, nginx 1 MB | `docker stats` | same |
| Response time from outside | front page 0.06 s, `/api/search` 0.07 s | `curl -w %{time_total}` from Denmark | |

## Decisions

| Decision | Instead of | Why | PR |
|---|---|---|---|
| Log searches in a PostgreSQL table | A log file; Prometheus labels | Queryable with SQL, in the nightly backup; a metric per query would be a time series per query | #175 |
| Store query, language, result count, source; nothing about who searched | Also the IP or user | Enough to decide what to scrape, and no personal data | #175 |
| Write the log row before answering, no queue | A background queue | 1–6 ms against ~70 ms per request; a queue loses rows on a crash | #175 |
| Scraper in Go, a second binary in the app image | Python/Scrapy; a separate image | Same language and build as the app; the VM pulls one image | #177 |
| Run the scraper on demand on the VM (`scripts/run-scraper.sh`) | A permanent service; a laptop through an SSH tunnel; a separate VM; a scheduled GitHub Action | 887 MB RAM; the job takes a minute; the database is only reachable on the VM | #177 |
| Seeds from the most frequent searches that found nothing, mostly English Wikipedia | Danish sites | The simulator never sends `language`, so it only sees English pages | #177 |
| robots.txt (RFC 9309), 1 request/s per host, a User-Agent with a link to the repo | | The politeness and legality rules of the assignment | #177 |
| A dash between spaces separates words | Leave `websearch_to_tsquery` as is | It read `lyngby - fc nordsjælland` as "without fc" | #179 |
| Fall back to pages with any of the words | Show nothing | 18% instead of 59% empty; the cost is weak results for searches with no good page | #179 |
| Not yet: fall back to Danish pages when no `language` is given | | Would change what #175 logs as the language; follow-up after #175 | #179 |
| No index on `pages(language)` | The index the issue asked for | Created on 47,000 pages and never used by any query | #182 |
| Content-Security-Policy without inline script; Grafana and Swagger UI left out | `'unsafe-inline'` | Inline script is what an injection needs; moving one script to a file was enough | #180 |
| HSTS for one year, no `includeSubDomains` | Including subdomains | The other subdomains of swag.dk are not ours | #180 |
| Footer and weather greys to `#666` | | WCAG AA asks for 4.5:1; `#888` and `#999` gave 2.7–3.3:1 | #181 |
| Remove the junk files; no `.mailmap` | A `.mailmap` | GitHub already groups commits per account; it would put our e-mail addresses in a file | #174 |
| Secret scanning and push protection on | | Free for public repositories; blocks a pushed key before it lands | repo setting |

## Found, not fixed

- `main.go` ignores the error of `http.ListenAndServe`: if port 8080 is taken, the app prints
  "Server running on :8080" and exits with code 0.
- Grafana Live's WebSocket (`/grafana/api/live/ws`) answers 400 because nginx does not pass
  WebSocket upgrades on. Dashboards still load.
- `python` is the most frequent search (59 times) but no page was about Python: it always found
  pages that mention it, so it was never on the list of empty searches. #177 now seeds Python
  and Java too.
- Searches still empty after #177 and #179: Danish words only on Danish pages (`kollision`,
  `sygdom`), `livescore` (no page), `ekstrabladet` (the page says "Ekstra Bladet").

## Proposed, not decided

- **Terraform, and whether to move to AWS.** Proposal: write Terraform for Azure (the course's
  own Terraform material uses `azurerm`) plus cloud-init for what was set up by hand (Docker, swap,
  fail2ban, certbot), and use another member's Azure for Students credits; do not move to AWS.
  The deploy uses only SSH and compose, so the cloud is easy to change later.
