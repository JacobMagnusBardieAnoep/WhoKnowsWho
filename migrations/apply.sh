#!/bin/sh
# Applies the SQL files in this directory that the database has not had yet, in name order, and
# records each one in the schema_migrations table. Files that are already recorded are skipped,
# so it is safe to run on every start.
#
# The compose "migrate" service runs it before the app starts, locally and on the VM.
# The connection comes from DATABASE_URL when it is set, otherwise from the usual PG* variables
# (PGHOST, PGUSER, PGPASSWORD, PGDATABASE).
#
# Usage: apply.sh [migrations-dir]
set -eu

dir=${1:-$(dirname "$0")}

# The first migration. Databases from before this script existed already have its tables.
baseline=20261203132201_init_schema.sql

run_psql() {
	psql ${DATABASE_URL:+"$DATABASE_URL"} --no-psqlrc --quiet -v ON_ERROR_STOP=1 "$@"
}

# Until v0.14.0 the postgres image created the tables itself from the first migration, without
# recording it. A database that has the users and pages tables but no record of any migration
# is in that state: record the first migration instead of running it a second time.
run_psql -v baseline="$baseline" <<'SQL'
SET client_min_messages = warning;
CREATE TABLE IF NOT EXISTS schema_migrations (
  filename   TEXT PRIMARY KEY,
  applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
INSERT INTO schema_migrations (filename)
SELECT :'baseline'
WHERE to_regclass('users') IS NOT NULL
  AND to_regclass('pages') IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM schema_migrations);
SQL

found=0
for f in "$dir"/*.sql; do
	[ -e "$f" ] || break
	found=1
	name=$(basename "$f")
	applied=$(
		run_psql -At -v name="$name" <<'SQL'
SELECT count(*) FROM schema_migrations WHERE filename = :'name';
SQL
	)
	if [ "$applied" -ne 0 ]; then
		continue
	fi

	echo "Applying $name"
	# One transaction: the file and its record are saved together or not at all, so a failed
	# migration leaves nothing half done and is tried again on the next run
	run_psql -v name="$name" -v file="$f" <<'SQL'
BEGIN;
\i :file
INSERT INTO schema_migrations (filename) VALUES (:'name');
COMMIT;
SQL
done

if [ "$found" -eq 0 ]; then
	echo "No .sql files in $dir" >&2
	exit 1
fi
echo "Migrations are up to date"
