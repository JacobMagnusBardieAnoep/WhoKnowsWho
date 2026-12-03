# ¿Who Knows?

Before Google, before Bing, before anyone thought to ask a chatbot — there was WhoKnows. A search engine from a simpler age, built in Flask, with the security posture of an unlocked bicycle. It went dormant. It should have stayed that way.

We have resurrected it in Go.

The living implementation is in [`backend/`](backend) and [`frontend/`](frontend). The original remains are preserved in [`src/`](src) for archaeological purposes only — new work goes in `backend/`/`frontend/`. A full autopsy of what we found (SQL injection, unsalted MD5, a hardcoded session secret, and other period-appropriate features) is in [`Docs/problems_with_the_codebase`](Docs/problems_with_the_codebase/problems_with_the_codebase.md). Do not deploy this to production. It has been dead once already.

## Prerequisites

- Go 1.26 or newer (see [`backend/go.mod`](backend/go.mod))
- Docker (running) and the [Supabase CLI](https://supabase.com/docs/guides/local-development/cli/getting-started) (`brew install supabase/tap/supabase`): the database is PostgreSQL, run locally by Supabase

## Running

The server reads its settings from `backend/.env` (git-ignored):

- `SESSION_HASH_KEY` (required): base64-encoded 32-byte key that signs the login cookie. The server refuses to start without it.
- `DATABASE_URL` (required): the PostgreSQL connection string. Locally that is the Supabase stack below; in production the Supabase project.
- `COOKIE_SECURE` (optional, default `false`): set to `true` once the site is served over HTTPS.

Create the file once:

```bash
cd backend
echo "SESSION_HASH_KEY=$(head -c 32 /dev/urandom | base64)" > .env
echo "DATABASE_URL=postgresql://postgres:postgres@127.0.0.1:54322/postgres" >> .env
echo "COOKIE_SECURE=false" >> .env
```

Then, every time you develop:

```bash
supabase start -x postgrest   # from the repo root: local Postgres in Docker, applies supabase/migrations/
cd backend
go run .
```

Server starts on `http://localhost:8080`. `supabase start` prints a Studio URL (`http://127.0.0.1:54323`) where you can browse the tables. The database keeps its data between runs; `supabase db reset` wipes it and re-applies the migrations, and `supabase stop` shuts it down. (`-x postgrest` skips Supabase's REST API, which the app does not use.)

The tables are defined by the SQL files in [`supabase/migrations/`](supabase/migrations), not by the app. To change the schema, run `supabase migration new <name>`, write the SQL, and run `supabase db reset` to apply it locally. Production gets it with `supabase db push --remote`.

`go test ./...` (in `backend/`) needs the same local database: every test creates its own throwaway schema from the migrations and drops it afterwards, so your local data is left alone. Set `TEST_DATABASE_URL` to use another database.

On startup the app loads the 51 searchable pages from `backend/seed/pages.json` (try searching for `python`). There are no ready-made users: register an account on your local site to log in.

### With Docker

Generate your `backend/.env` with the session key first (see above), then from the repo root:

```bash
docker compose up --build
```

The app runs on `localhost:8080`. Inside the container `127.0.0.1` is the container itself, so to reach the local Supabase database set `DATABASE_URL=postgresql://postgres:postgres@host.docker.internal:54322/postgres` in `backend/.env` while you use Docker.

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
