# Load test

`loadtest/simulator.js` is a [k6](https://k6.io) script that sends the course simulator's own mix of requests to the site. It starts at the simulator's busiest rate and goes up to 100 times that, to show how far the VM goes and where it breaks.

## What it sends

- **The mix.** The simulator's requests per route while it ran (3–4 December, from Prometheus): the front page, page searches (`/?q=`), the CSS file, the login and register pages, login, `/api/search`, the weather page and API, logout and register.
- **The searches.** The simulator's own 978 queries, each as often as it sent them (`loadtest/queries.tsv`, from the nginx log).
- **The steps.** Multiples of the simulator's busiest minute, which had 26 requests:

  | Step | Requests a minute | Requests a second | How long |
  |---|---|---|---|
  | 1× | 26 | 0.43 | 10 minutes |
  | 5× | 130 | 2.2 | 5 minutes |
  | 20× | 520 | 8.7 | 5 minutes |
  | 50× | 1,300 | 22 | 5 minutes |
  | 100× | 2,600 | 43 | 5 minutes |

- **Where it stops.** When the 95th percentile passes 6 seconds (the simulator gives up on `/api/search` after 6 s), or when more than 5% of requests fail. It never keeps hammering a site that is already down.
- **Its users.** Every user it creates, for logins and for registering, starts with a prefix made at the start of the run, such as `ltmxos97d4_`. The last line k6 prints names the prefix.

## How to run it

Against your local stack, a 40-second check that the script works:

```
docker compose up -d --build
mkdir -p loadtest/out
docker run --rm -i --network host --user "$(id -u):$(id -g)" \
  -v "$PWD/loadtest:/lt:ro" -v "$PWD/loadtest/out:/out" grafana/k6 run \
  -e BASE_URL=http://localhost:8080 -e PROFILE=quick /lt/simulator.js
```

Against production, the same with `-e BASE_URL=https://whoknows.swag.dk -e PROFILE=full --summary-export /out/summary.json`. It takes 30 minutes and creates about 900 users. Agree on it with the group first: it is real load on the real site.

- `--network host`: on some machines, a container on Docker's default network cannot reach the site, and every request times out.
- `--user`: lets k6 write the summary to `loadtest/out/`, which git ignores.
- Add `-e DEBUG=1` to print every failed request.

While it runs, watch the dashboard and `vmstat 5` on the VM.

## Cleaning up afterwards

`loadtest/cleanup.py` prints the SQL that counts, and then deletes, the run's users and the searches it logged in `search_log`. A search counts as the test's when it was logged during the run and its text is one of the test's queries, so a real visitor's search during the run stays.

```
# Count; changes nothing
python3 loadtest/cleanup.py --prefix ltmxos97d4_ --from 2026-12-15T14:14:30Z --to 2026-12-15T14:44:45Z \
  | ssh <vm> 'cd /srv/whoknows && ENV_FILE=.env docker compose exec -T db psql -U postgres -X -q -v ON_ERROR_STOP=1'

# Delete, with the counts from above. If either count differs, nothing is deleted.
python3 loadtest/cleanup.py --prefix ltmxos97d4_ --from 2026-12-15T14:14:30Z --to 2026-12-15T14:44:45Z \
  --delete --users 898 --searches 4780 | ssh <vm> '...'
```

## Results, 15 December 2026

Both runs went from a laptop in Denmark to production, so the times include the network and nginx. The Grafana screenshots of both runs are with the group's notes.

### First run: v1.0.0, stopped at 20×

| Step | Requests | Failed | p50 | p95 | p99 |
|---|---|---|---|---|---|
| 1× | 259 | 0 | 19 ms | 128 ms | 1,008 ms |
| 5× | 642 | 0 | 19 ms | 157 ms | 575 ms |
| 20× (stopped after 3 minutes) | 1,459 | 0 | 29 ms | 9,719 ms | 20,001 ms |

In the first minute of 20× the app answered 7.7 requests a second with a p95 of 86 ms and used 6% of a CPU. Then someone opened the Grafana dashboard, and the VM ran out of memory (#188).

- Grafana held 111 MB in swap, and every 30-second refresh read it back from disk.
- That pushed the app and PostgreSQL out to swap, and every route, `GET /` too, took up to 30 seconds.
- v1.0.1 (#189) fixed it: only Grafana's Prometheus plugin loads, the app and the database cannot be swapped out, and Grafana is capped at 320 MB.

### Second run: v1.0.1, with the dashboard open the whole time

| Step | Requests | Failed | p50 | p95 | p99 | Slowest |
|---|---|---|---|---|---|---|
| 1× | 259 | 0 | 19 ms | 87 ms | 217 ms | 0.3 s |
| 5× | 642 | 0 | 19 ms | 90 ms | 398 ms | 0.9 s |
| 20× | 2,536 | 1 | 17 ms | 185 ms | 2,563 ms | 14.2 s |
| 50× | 6,435 | 0 | 16 ms | 124 ms | 377 ms | 2.3 s |
| 100× | 12,892 | 0 | 16 ms | 134 ms | 405 ms | 3.5 s |

Inside the app (Prometheus), per step:

| Step | Requests a second | p95 | App CPU (of one core; the VM has two) | App memory |
|---|---|---|---|---|
| 1× | 0.43 | 87 ms | 0.4% | 30 MB |
| 5× | 2.2 | 97 ms | 2% | 31 MB |
| 20× | 8.6 | 131 ms | 7% | 36 MB |
| 50× | 22 | 99 ms | 18% | 38 MB |
| 100× | 43 | 134 ms | 35% | 39 MB |

### What the runs show

- **100 times the simulator's busiest minute passed:** 43 requests a second at p95 134 ms, with no errors. That held with the Grafana dashboard open throughout.
- **We did not find the app's limit.** At 43 requests a second it used a third of one CPU and 39 MB. Login and register are the most expensive requests (bcrypt, about 75 ms each).
- **The VM's memory is still the weak point.** Grafana sits at its 320 MB cap and swaps inside it. When that keeps the disk busy, requests that write wait for it: `/api/search`, which logs every search, register and login. That caused the one bad minute (14:31–14:32, p99 up to 10 s).
- **The one failed request** was a 500 on `/api/search` at 14:31:05, during that minute. The app opened a new database connection, and looking up the name `db` in Docker's DNS timed out.
- **Not tested:** load from more than one place, load longer than 5 minutes per step, and what happens when the VM runs out of CPU credits. The VM is a burstable B-series machine, so a long load far above its baseline would be throttled.
