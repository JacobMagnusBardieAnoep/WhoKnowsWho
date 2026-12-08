# ¿Who Knows?

Before Google, before Bing, before anyone thought to ask a chatbot — there was WhoKnows. A search engine from a simpler age, built in Flask, with the security posture of an unlocked bicycle. It went dormant. It should have stayed that way.

We have resurrected it in Go.

The living implementation is in [`backend/`](backend) and [`frontend/`](frontend). The original remains are preserved in [`src/`](src) for archaeological purposes only — new work goes in `backend/`/`frontend/`. A full autopsy of what we found (SQL injection, unsalted MD5, a hardcoded session secret, and other period-appropriate features) is in [`Docs/problems_with_the_codebase`](Docs/problems_with_the_codebase/problems_with_the_codebase.md). Do not deploy this to production. It has been dead once already.

## Prerequisites

- Go 1.26 or newer (see [`backend/go.mod`](backend/go.mod))

## Running

The server reads its settings from `backend/.env` (git-ignored):

- `SESSION_HASH_KEY` (required): base64-encoded 32-byte key that signs the login cookie. The server refuses to start without it.
- `COOKIE_SECURE` (optional, default `false`): set to `true` once the site is served over HTTPS.

Create the file once:

```bash
cd backend
echo "SESSION_HASH_KEY=$(head -c 32 /dev/urandom | base64)" > .env
echo "COOKIE_SECURE=false" >> .env
go run .
```

Server starts on `http://localhost:8080`. The SQLite database (`backend/whoknows.db`) is created automatically on first run.

On startup the app loads the 51 searchable pages from `backend/seed/pages.json` (try searching for `python`). There are no ready-made users: register an account on your local site to log in.

### With Docker

Generate your `backend/.env` with the session key first (see above), then from the repo root:

```bash
docker compose up --build
```

The app runs on `localhost:8080`. The SQLite DB is stored in the named volume `whoknows-data`, so it survives `docker compose down`. `docker compose down -v` deletes it.

On the VM the port is bound to localhost only; all outside traffic goes through nginx over HTTPS.

## Routes

- Pages: `/`, `/login`, `/register`, `/weather`
- API: `/api/search`, `/api/login`, `/api/register`, `/api/logout`, `/api/weather`
- API docs: `/swagger/`

## Deployment

Pushing to `main` deploys automatically: [`deploy.yaml`](.github/workflows/deploy.yaml) builds the backend, copies the binary and `frontend/` to the Azure VM, and restarts the `whoknows` systemd service. The SQLite database lives on the VM and persists across deploys.

Pull requests and pushes to `dev`/`main` run [`ci.yaml`](.github/workflows/ci.yaml) (build, vet, test, lint).

## Regenerating the API spec

Endpoint docs are generated from `@Summary`/`@Router` annotations in [`backend/main.go`](backend/main.go) with [swag](https://github.com/swaggo/swag). The output in `backend/docs/` is committed, so regenerate and commit it after changing an endpoint's annotations:

```bash
make spec
```

Run this command from the repository root. It uses the pinned Swagger generator version. Commit the generated files alongside any annotation changes. CI runs `make spec-check` and fails if regeneration changes the committed specification.

## Conventions

Branching, commit messages, pull requests and releases: [`Docs/conventions_contract/`](Docs/conventions_contract)
