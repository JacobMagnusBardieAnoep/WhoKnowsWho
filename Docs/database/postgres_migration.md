# Moving production from SQLite to PostgreSQL

How the data gets from the SQLite file on the VM into the PostgreSQL `db` service, how to check
it, and how to go back (issue #125).

## What happens

The switch is part of the normal deploy of the release that contains the PostgreSQL change. The
"Start the stack on the VM" step in `deploy.yaml` runs
[`scripts/migrate-sqlite-to-postgres.sh`](../../scripts/migrate-sqlite-to-postgres.sh), which:

1. Starts the `db` service and runs the `migrate` service, which creates the tables from `migrations/`.
2. Stops the old app, which still writes to SQLite, so nobody can register after the copy is taken.
3. Copies the pages and the users into PostgreSQL. Users keep their ids, because the session
   cookie of a logged-in user holds the id. Each table is one transaction, rolled back unless
   every row arrived.
4. Leaves the app stopped. The deploy then starts the new app on PostgreSQL.

The site is down between step 2 and the new app answering: about 2 seconds in the rehearsal.

The script only reads `/srv/whoknows/data/whoknows.db`. On every later deploy it sees that
PostgreSQL already has users and does nothing.

## If the copy fails

The script starts the old app again, also when it is interrupted, and the deploy fails before
anything else changes. The site
is back on SQLite and PostgreSQL holds no users. Fix the cause and re-run the deploy.

## Before the release

- The `POSTGRES_PASSWORD` secret exists in GitHub (letters, digits, `_` and `-` only).
- The newest backup in `/home/azureuser/backups/whoknows` is less than 12 hours old.

## Check afterwards

```bash
cd /srv/whoknows && export ENV_FILE=/srv/whoknows/.env
sudo sqlite3 -readonly data/whoknows.db "SELECT count(*) FROM users; SELECT count(*) FROM pages;"
docker compose exec -T db psql -U postgres -c "SELECT count(*) FROM users" -c "SELECT count(*) FROM pages"
```

The numbers match right after the switch. Then log in on the site with an account from before.

## Going back

The SQLite file is untouched, so the previous release still works with it: re-run the deploy of
the previous release. Users who registered on PostgreSQL after the switch are not in SQLite and
would have to register again, so go back early or not at all.

## After the switch

- Root's own crontab on the VM still has the hand-made backup lines from before the job moved
  into the repo. They back up the SQLite file, which no longer changes: remove them with
  `sudo crontab -e`. The job in `/etc/cron.d/whoknows-backup` is the one that counts.
- Once nobody wants to go back: delete `/srv/whoknows/data`, then remove the copy step from
  `deploy.yaml`, this script, and the `/data` volume of the `app` service in `compose.yaml`.

## Backups

`scripts/backup-db.sh` runs at 03:00 and 15:00 (`scripts/whoknows-backup.cron`). It takes a `pg_dump` of
the `db` service and restores it into a scratch database before it reports success, so every
backup in the folder has been restored once. A backup without users is rejected. Backups older
than 14 days are deleted. The files belong to root, hence the `sudo` below.

Restore a backup into the live database (this replaces all data):

```bash
cd /srv/whoknows && export ENV_FILE=/srv/whoknows/.env
docker compose stop app
docker compose exec -T db psql -U postgres -c "DROP TABLE IF EXISTS schema_migrations"
sudo cat /home/azureuser/backups/whoknows/whoknows-<timestamp>.dump |
  docker compose exec -T db pg_restore -h 127.0.0.1 -U postgres --clean --if-exists --no-owner --dbname postgres
docker compose run --rm migrate
docker compose start app
```

The two extra lines keep the tables and the list of applied migrations in step. A backup holds
the tables as they were when it was taken. Without the `DROP`, a backup from before a migration
would bring back the old tables while `schema_migrations` still says the migration is applied,
and the app would fail on the missing column. With it, the list comes from the backup itself
(or is rebuilt, for a backup from before `schema_migrations` existed), and `migrate` then applies
whatever the restored database is missing. See [`migrations.md`](migrations.md).

## Rehearsal (2026-12-08, local)

Run against a SQLite file shaped like production: 7667 users with ids up to 7680, bcrypt hashes
stored as blobs, non-ASCII usernames, a page without content. The SQLite client was version
3.34.1, the one on the VM.

| Case | Result |
|---|---|
| Copy | Every user and page identical in PostgreSQL, row by row; next user id continues after the highest copied id |
| Old app running, then the two deploy commands | About 2 seconds without answers; a user registered on SQLite just before could log in afterwards |
| A row PostgreSQL rejects | Transaction rolled back, old app started again and answering, PostgreSQL still empty |
| Tables missing in PostgreSQL | Script stops before it touches the old app |
| Run again after a successful copy | Does nothing, app keeps running |
| Backup, then delete users and restore the backup | All users and pages back |

Not rehearsed: the copy on the VM itself. Read-only checks on the production file showed that
every text value is valid UTF-8 and that every page has language `en`.
