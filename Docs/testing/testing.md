# Testing

## What we test

| Type | Where | What it checks |
|---|---|---|
| Unit | `backend/queries_test.go` | `cleanQuery` and `searchPages`: matching on title and content, word forms, ranking, quotes/`or`/minus, language filter, input PostgreSQL would reject, description shortened |
| Integration | `backend/integration_test.go`, `backend/main_test.go` | Register → login → logout through the real router (`newMux`) on an `httptest` server, each test with its own throwaway PostgreSQL schema; register validation; `/api/search` without `q` |
| End-to-end | `e2e/tests/selectors.spec.js` | A real browser (Playwright, Chromium) searches, registers, logs in and logs out by clicking the selectors the simulator uses |
| API contract | `make spec-check` | The generated OpenAPI spec in `backend/docs/` matches the code |

All of them run in CI (`.github/workflows/ci.yaml`) on every pull request to `dev` and `main`.

## How to run

```bash
# Go unit and integration tests
cd backend
go test ./...

# End-to-end (starts the app itself on port 8080)
cd e2e
npm ci
npx playwright install chromium
npx playwright test
```

## Load test (once, by hand)

On 15 December 2026, while the simulator was off, we load tested production with [k6](https://k6.io). It replayed the simulator's mix of requests (pages, search, register, login, logout, weather) at 1×, 5×, 20×, 50× and 100× the simulator's busiest minute, which was 26 requests a minute.

- **First run, v1.0.0:** stopped at 20×. Opening the Grafana dashboard pushed the app and PostgreSQL into swap, and the VM waited on its disk (#188). Fixed in #189.
- **Second run, v1.0.1, with the dashboard open the whole time:** every step passed. At 100× (43 requests a second) the p95 was 134 ms seen from Denmark, and the app used a third of one CPU core. 1 request of 22,784 failed (#195).

The test is not part of CI, because it loads the production VM, and its users and searches had to be deleted afterwards. The script was a one-off and is not kept in the repository. The results are the basis for the response times in our service level agreement.

## Test types we skipped, and why

- **More browsers:** our inputs and buttons are plain HTML that works the same in every browser, and each extra browser slows CI down.
- **Smoke test after deploy:** `deploy.yaml` already waits for the app to answer before it tags a release. A fuller check is tracked in #80.
- **Weather:** it calls an external API, so testing it needs a fake version of that API. Weather isn't part of the simulation.
- **Fuzz and mutation testing:** our input handling is small (query placeholders and `cleanQuery`), so there is little for them to find.
- **Visual regression:** the design may change freely. Only the selectors must stay, and the end-to-end test covers those.