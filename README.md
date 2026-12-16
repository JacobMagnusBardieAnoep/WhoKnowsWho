# ¿Who Knows?

Before Google, before Bing, before anyone thought to ask a chatbot — there was WhoKnows. A search engine from a simpler age, built in Flask, with the security posture of an unlocked bicycle. It went dormant. It should have stayed that way.

We have resurrected it in Go.

The living implementation is in [`backend/`](backend) and [`frontend/`](frontend). The original remains are preserved in [`src/`](src) for archaeological purposes only — new work goes in `backend/`/`frontend/`. A full autopsy of what we found (SQL injection, unsalted MD5, a hardcoded session secret, and other period-appropriate features) is in [`Docs/problems_with_the_codebase`](Docs/problems_with_the_codebase/problems_with_the_codebase.md). Do not deploy this to production. It has been dead once already.

## Prerequisites

- Go 1.26 or newer (see [`backend/go.mod`](backend/go.mod))
- Docker (running): the database is PostgreSQL, run by the `db` service in [`compose.yaml`](compose.yaml)

## Running

The server reads its settings from `backend/.env` (git-ignored):

- `SESSION_HASH_KEY` (required): base64-encoded 32-byte key that signs the login cookie. The server refuses to start without it.
- `DATABASE_URL` (required): the PostgreSQL connection string. Locally that is the compose `db` service below. When the app itself runs in compose (locally or on the VM), compose sets it and this value is ignored.
- `COOKIE_SECURE` (optional, default `false`): set to `true` once the site is served over HTTPS.

Create the file once:

```bash
cd backend
echo "SESSION_HASH_KEY=$(head -c 32 /dev/urandom | base64)" > .env
echo "DATABASE_URL=postgresql://postgres:postgres@127.0.0.1:15432/postgres?sslmode=disable" >> .env
echo "COOKIE_SECURE=false" >> .env
```

Then, every time you develop:

```bash
docker compose up migrate   # from the repo root: starts Postgres on 127.0.0.1:15432 and applies new migrations
cd backend
go run .
```

Server starts on `http://localhost:8080`. Browse the tables with `docker compose exec db psql -U postgres`. The database keeps its data in the `postgres-data` volume between runs; `docker compose down -v` wipes it (and the other volumes), and the next start applies the migrations again.

The tables are defined by the SQL files in [`migrations/`](migrations), not by the app. The compose `migrate` service runs [`migrations/apply.sh`](migrations/apply.sh) before the app starts, locally and on the VM: it applies the files the database has not had yet, in name order, and records them in the `schema_migrations` table. To change the schema, add a new file named `<timestamp>_<name>.sql`; never edit a file that has already been applied somewhere. [`Docs/database/migrations.md`](Docs/database/migrations.md) has the details.

`go test ./...` (in `backend/`) needs the same local database: every test creates its own throwaway schema from the migrations and drops it afterwards, so your local data is left alone. Set `TEST_DATABASE_URL` to use another database.

On startup the app loads the 51 searchable pages from `backend/seed/pages.json` (try searching for `python`). There are no ready-made users: register an account on your local site to log in.

### With Docker

Generate your `backend/.env` with the session key first (see above), then from the repo root:

```bash
docker compose up --build
```

The app runs on `localhost:8080` and starts after the `db` service is healthy and the `migrate` service has applied the migrations. Compose points it at `db:5432` itself, whatever `DATABASE_URL` says in `backend/.env`.

On the VM the port is bound to localhost only; all outside traffic goes through nginx over HTTPS.

## Routes

- Pages: `/`, `/login`, `/register`, `/weather`
- API: `/api/search`, `/api/login`, `/api/register`, `/api/logout`, `/api/weather`
- API docs: `/swagger/`

## Deployment

Pushing to `main` deploys automatically: [`deploy.yaml`](.github/workflows/deploy.yaml) takes the image that was built and tested on `dev`, copies the compose files and their config files to the Azure VM, and starts the site there with Docker Compose (`compose.server.yaml`: nginx with HTTPS, the app and PostgreSQL). Prometheus and Grafana run on a second VM on AWS (`compose.monitoring.yaml`), created with Terraform in [`infra/monitoring`](infra/monitoring) and deployed by the same workflow; [`Docs/monitoring/monitoring_vm.md`](Docs/monitoring/monitoring_vm.md) explains that setup. The PostgreSQL data lives in the `postgres-data` volume on the VM and persists across deploys. It is backed up every night ([`Docs/database/postgres_migration.md`](Docs/database/postgres_migration.md) explains the backups and the move from SQLite).

Pull requests and pushes to `dev`/`main` run [`ci.yaml`](.github/workflows/ci.yaml) (build, vet, test, lint).

## Regenerating the API spec

Endpoint docs are generated from `@Summary`/`@Router` annotations in [`backend/main.go`](backend/main.go) with [swag](https://github.com/swaggo/swag). The output in `backend/docs/` is committed, so regenerate and commit it after changing an endpoint's annotations:

```bash
make spec
```

Run this command from the repository root. It uses the pinned Swagger generator version. Commit the generated files alongside any annotation changes. CI runs `make spec-check` and fails if regeneration changes the committed specification.

## Service level agreement

Uptime, response time, incident handling, security and compliance: [`Docs/sla/sla.md`](Docs/sla/sla.md).

## Conventions

Branching, commit messages, pull requests and releases: [`Docs/conventions_contract/`](Docs/conventions_contract)
