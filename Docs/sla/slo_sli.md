# Service level objectives and indicators

[sla.md](sla.md) is what we promise the people who use WhoKnowsWho. This page is what we aim for
ourselves, how we measure it, and what we have measured so far.

- An **SLI** (service level indicator) is a measurement, such as the share of requests answered
  within 0.5 seconds.
- An **SLO** (service level objective) is our own target for an SLI. It is stricter than the
  SLA, so we see a problem coming before we break a promise.
- The **SLA** (service level agreement) is the promise to the users.

## Indicators and targets

All are measured over a calendar month.

| SLI | What counts as good | Measured by | SLO, our target | SLA, the promise |
|---|---|---|---|---|
| Availability | The app answers | Prometheus every 5 s, from inside the server; Postman once an hour, from outside | **99.9%** (43 min down in 30 days) | 99.5% (3 h 36 min) |
| Response time | A request is answered within 0.5 s | `whoknows_http_request_duration_seconds` | **99%** of requests | 95% |
| Server errors | A request is answered without a 5xx status | `whoknows_http_requests_total` | **under 0.1%** of requests | under 0.5% |

[Docs/monitoring/metrics.md](../monitoring/metrics.md) describes the two metrics.

## Queries

Run them in Prometheus, or in Grafana with `[30d]` replaced by `[$__range]` and the time range
set to "This month". Prometheus keeps 30 days of data, so `[30d]` is the longest window it can
answer.

Availability, from inside the server (share of 5-second scrapes in which Prometheus reached the
app):

```promql
avg_over_time(up{job="whoknows"}[30d])
```

Response time (share of requests answered within 0.5 s; `0.5` is one of the histogram's bucket
limits):

```promql
sum(increase(whoknows_http_request_duration_seconds_bucket{le="0.5"}[30d]))
/
sum(increase(whoknows_http_request_duration_seconds_count[30d]))
```

Server errors (share of requests answered with a 5xx):

```promql
sum(increase(whoknows_http_requests_total{status=~"5.."}[30d]))
/
sum(increase(whoknows_http_requests_total[30d]))
```

For comparison with the numbers below, the 95th percentile of the response time:

```promql
histogram_quantile(0.95, sum by (le) (rate(whoknows_http_request_duration_seconds_bucket[30d])))
```

Availability from outside is the run history of the Postman monitor in Postman: each failed run
counts as downtime until the next run that passes.

## Measured so far

Prometheus has data from 3 December 2026. It splits into three periods that must not be mixed:
the course's simulator sent traffic until 4 December 13:49 UTC, and the release on 8 December
moved the database from SQLite to PostgreSQL.

| Period (UTC) | Availability, inside | Within 0.5 s | Server errors | p95 |
|---|---|---|---|---|
| A. Simulator, SQLite: 3 Dec 10:29 to 4 Dec 13:49 (27 h) | 97.59% | 87.29% | 0.39% (40 of 10,216) | 2,221 ms |
| B. No simulator, SQLite: 4 Dec 13:49 to 8 Dec 12:00 (94 h) | 98.33% | 92.96% | 0.26% (6 of 2,343) | 793 ms |
| C. No simulator, PostgreSQL: 8 Dec 12:00 to 15 Dec 10:33 (167 h) | 99.97% | 99.78% | 0% (0 of 5,775) | 5 ms |
| Load test, PostgreSQL, 1× to 100× the simulator's busiest minute, 15 Dec (30 min) | not measured | over 99% in every step (p99 at most 475 ms) | 1 of 22,764 | at most 134 ms per step |

- With SQLite, the site would have broken the SLA's availability and response time in both
  periods. That is one reason for the move to PostgreSQL, and one reason the SLA promises no
  more than it does.
- Period C meets every SLO, but without the simulator: 35 requests an hour against A's 374.
  PostgreSQL meets the simulator's traffic for the first time in January.
- The load test ran with k6 from a laptop in Denmark, in 5-minute steps up to 43 requests a
  second. The numbers in the table are measured inside the app, like the SLIs.
- About 980 of the 1,113 requests to `/api/search` in period C were our own: on 15 December we
  replayed logged simulator searches to measure the search changes.

## Error budget

The SLOs leave room for failure, and that room is the error budget. In a 30-day month:

- availability 99.9%: 43 minutes down;
- response time 99%: 1 request in 100 slower than 0.5 seconds;
- server errors 0.1%: 1 request in 1,000.

For example, in period C Prometheus missed 40 scrapes (3 min 20 s), and stopping the server on
15 December to save credits left 12 minutes without data. Together that is about 15 minutes: a
third of a month's availability budget, used in one week.

When a month's budget is used up, the releases for the rest of that month contain fixes only,
no new features, and we write in a GitHub issue what used the budget.

## What the indicators miss

- **Prometheus runs on the same server.** `up` shows that Prometheus reached the app's metrics
  endpoint. It does not check the database (`/health` does), and when the server, nginx or the
  network is down, Prometheus records nothing at all rather than a failure. So the query above
  shows too high a number when the whole server is down; the 12 minutes on 15 December are not
  in period C's 99.97%.
- **The Postman monitor runs once an hour,** because Postman's free plan allows 1,000 requests a
  month. An outage shorter than an hour can fall between two checks, and one failed check counts
  as up to an hour of downtime.
- **Response time is measured inside the app.** It leaves out nginx, TLS and the network. From
  Denmark, the whole request for the front page took 0.06 seconds with `curl` on 15 December.
- **A request that never reaches the app,** because nginx or the server is down, is not counted
  as an error or as a slow request.
- **There are no alerts.** An SLO that is about to be broken shows only when someone looks at the
  dashboard or runs the queries.

## Not done yet

- A check from outside every few minutes instead of once an hour.
- Alert rules for the SLOs, so a breach reaches us without anyone looking.
- A Grafana panel with the three SLIs for the current month.
