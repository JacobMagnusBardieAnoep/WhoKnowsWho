# Database migrations

How a change to the tables gets from a pull request into every database, including production.

## How it works

The tables are defined by the SQL files in [`migrations/`](../../migrations). The compose
`migrate` service runs [`migrations/apply.sh`](../../migrations/apply.sh), which:

1. Creates the table `schema_migrations` if it is missing.
2. Goes through the `.sql` files in name order and skips the ones listed in `schema_migrations`.
3. Runs each new file in one transaction together with its row in `schema_migrations`. If the
   file fails, nothing of it is kept and the script stops with an error.

| Where | When it runs |
|---|---|
| Locally | `docker compose up migrate` (for `go run .`), or any `docker compose up`: the app waits for it |
| CI, end-to-end job | `sh migrations/apply.sh` against the job's postgres container |
| Go tests | Not used: every test applies all files to its own throwaway schema (`helpers_test.go`) |
| Production | The deploy runs `docker compose run --rm migrate` before it replaces the app |

Until v0.14.0 the postgres image created the tables itself, the first time it started with an
empty volume, and never looked at `migrations/` again. A database from that time has the tables
but no `schema_migrations`. The script recognises that and records the first migration as
applied instead of running it again.

## Adding a migration

1. Add `migrations/<timestamp>_<name>.sql`, with the timestamp as `YYYYMMDDHHMMSS` so the files
   sort in the order they were written.
2. Never change a file that has been merged: databases that already ran it will not run it
   again. Write a new file instead.
3. No `BEGIN` or `COMMIT` in the file. The script wraps it in a transaction, which also means
   statements that cannot run in one (`CREATE INDEX CONCURRENTLY`) do not work here.
4. Keep the change compatible with the app version that is running. On a deploy the migration
   is applied first, while the previous app still serves requests. Adding a column or an index
   is fine; renaming or dropping something the old app uses breaks it until the new app is up.
5. Mind the size of the table. Adding a stored generated column, as the full-text search
   migration does, rewrites the table and blocks it meanwhile. With 52 pages that is instant;
   on a large table it is downtime.

## When a migration fails on a deploy

The deploy stops at the `migrate` step and fails. The previous app keeps running, the failed
file left nothing behind, and files before it stay applied. One exception to "keeps running":
when a release also changes the `db` service in `compose.yaml`, compose restarts the database
at this step, and the app loses its connections for a few seconds. Fix the file's content in a new
pull request (the failed file was never recorded, so it may be changed) and release again.

This order matters: if `docker compose up` ran the migration on its own, compose would already
have replaced the app container and would then refuse to start it, leaving the site down. That
was found while rehearsing this setup.

## Restoring a backup

A backup brings back the tables as they were, so the list of applied migrations has to follow.
The restore steps in [`postgres_migration.md`](postgres_migration.md#backups) drop
`schema_migrations` first and run `migrate` afterwards for that reason.

## Check

```bash
docker compose exec -T db psql -U postgres -c "SELECT * FROM schema_migrations ORDER BY filename"
```

## Why a script and not a migration tool

It is the smallest step from what we had: plain SQL files, applied with `psql`. It has no way
to undo a migration and no checksums of applied files. Which migration tool we would move to,
and how, is part of the database decision in issue #166.
