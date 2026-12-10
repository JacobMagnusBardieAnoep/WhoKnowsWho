#!/usr/bin/env bash
# One-off: copies the users and pages from the old SQLite database into the PostgreSQL db
# service in compose.yaml. deploy.yaml runs it before it starts the new app, so the app never
# serves requests from an empty database. See Docs/database/postgres_migration.md.
#
# Usage: scripts/migrate-sqlite-to-postgres.sh <sqlite-file>
#   On the VM, first: export ENV_FILE=/srv/whoknows/.env
#
# Safe to run on every deploy: it does nothing when the SQLite file is gone or PostgreSQL already
# has users. Each table is copied in one transaction that is rolled back unless every row arrived.
# The SQLite file is only read, never changed: it stays behind as the way back.
set -euo pipefail

if [ "$#" -ne 1 ]; then
	echo "Usage: $0 <sqlite-file>" >&2
	exit 1
fi
sqlite_file="$1"

# compose.yaml lives one directory above this script, in the repo and on the VM
cd "$(dirname "$0")/.."

# Nothing below reads this script's own input. Without this, "docker compose exec" would swallow
# the rest of the deploy script when that is fed in through the SSH session.
exec < /dev/null

# "No file" is the only case where there is nothing to copy. A file that exists but cannot be
# read must stop the deploy: carrying on would start the new app on an empty database.
sqlite=(sqlite3)
if [ ! -r "$sqlite_file" ]; then
	if [ -x "$(dirname "$sqlite_file")" ] && [ ! -e "$sqlite_file" ]; then
		echo "No SQLite database at $sqlite_file: nothing to copy"
		exit 0
	fi
	# On the VM the file and its directory belong to the container's user (10001), so the
	# deploy user can only look at them with sudo
	if ! sudo -n true 2> /dev/null; then
		echo "Cannot look at $sqlite_file as $(id -un), and sudo is not available" >&2
		exit 1
	fi
	if ! sudo -n test -e "$sqlite_file"; then
		echo "No SQLite database at $sqlite_file: nothing to copy"
		exit 0
	fi
	sqlite=(sudo -n sqlite3)
fi
if ! "${sqlite[@]}" -readonly "$sqlite_file" "SELECT count(*) FROM users" > /dev/null; then
	echo "$sqlite_file exists but its users cannot be read (is sqlite3 installed, is the file intact?)" >&2
	exit 1
fi

# -h 127.0.0.1: while the postgres image sets up a new database it only listens on a socket, so
# a TCP connection succeeds only once the real server is running
psql_db() {
	docker compose exec -T db psql -h 127.0.0.1 -U postgres -d postgres --no-psqlrc --quiet -v ON_ERROR_STOP=1 "$@"
}

docker compose up -d db
# The tables come from the migrate service (migrations/apply.sh), not from the db image
docker compose run --rm -T migrate
users_in_postgres=""
for _ in $(seq 1 30); do
	users_in_postgres=$(psql_db -At -c "SELECT count(*) FROM users" 2> /dev/null) && break
	sleep 2
done
if [ -z "$users_in_postgres" ]; then
	echo "PostgreSQL is not answering, or the users table is missing (have the migrations run?)" >&2
	exit 1
fi
if [ "$users_in_postgres" -ne 0 ]; then
	echo "PostgreSQL already has $users_in_postgres users: nothing to copy"
	exit 0
fi

# Stop the app that still writes to SQLite, so nobody registers between the copy and the switch.
# If the script ends before the copy is complete, for any reason (an error, a lost SSH session,
# a cancelled deploy), start that app again: the site is back on SQLite as if nothing happened.
copied=0
restart_old_app() {
	if [ "$copied" -eq 0 ]; then
		echo "Copy not completed, starting the app on SQLite again" >&2
		# Users in PostgreSQL tell the next run that the copy is done. If this run got as far
		# as writing them, take them out again: people can now register in SQLite, and the
		# next run must copy everything, including them.
		psql_db -c "TRUNCATE users" ||
			echo "Could not empty the users table in PostgreSQL: do that by hand before the next deploy" >&2
		docker compose start app
	fi
}
trap restart_old_app EXIT
trap 'exit 1' HUP INT TERM
docker compose stop app

users=$("${sqlite[@]}" -readonly "$sqlite_file" "SELECT count(*) FROM users")
pages=$("${sqlite[@]}" -readonly "$sqlite_file" "SELECT count(*) FROM pages")
echo "Copying $pages pages and $users users from $sqlite_file"

# Every text column travels as hex (SQLite hex(), PostgreSQL decode()), so no character in a
# username or a page (quotes, commas, line breaks, a lone "\.") can be mistaken for CSV syntax.
# convert_from also rejects text that is not valid UTF-8 instead of storing it broken.
# FORCE_NOT_NULL: an empty CSV field is an empty text (a page without content), not NULL.

# The app may already have inserted its seed pages: ON CONFLICT DO NOTHING skips those. Page ids
# are not kept (nothing refers to them), but ORDER BY id keeps the order the pages were added
# in, which is the order search shows them in.
"${sqlite[@]}" -readonly -csv "$sqlite_file" \
	"SELECT id, hex(title), hex(url), hex(content), hex(language) FROM pages ORDER BY id" |
	psql_db --single-transaction \
		-c "CREATE TEMP TABLE old_pages (id BIGINT, title TEXT, url TEXT, content TEXT, language TEXT) ON COMMIT DROP" \
		-c "\\copy old_pages FROM pstdin WITH (FORMAT csv, FORCE_NOT_NULL (title, url, content, language))" \
		-c "UPDATE old_pages SET title = convert_from(decode(title, 'hex'), 'UTF8'), url = convert_from(decode(url, 'hex'), 'UTF8'),
			content = convert_from(decode(content, 'hex'), 'UTF8'), language = convert_from(decode(language, 'hex'), 'UTF8')" \
		-c "INSERT INTO pages (title, url, content, language) SELECT title, url, content, language FROM old_pages ORDER BY id ON CONFLICT DO NOTHING" \
		-c "DO \$\$ BEGIN
			IF (SELECT count(*) FROM old_pages) <> $pages
				OR EXISTS (SELECT 1 FROM old_pages o WHERE NOT EXISTS (SELECT 1 FROM pages p WHERE p.url = o.url)) THEN
				RAISE EXCEPTION 'not all % pages arrived', $pages;
			END IF;
		END \$\$"

# Users keep their ids: the session cookie of a logged-in user holds the id. setval moves the id
# counter past the copied ids, so the next user to register does not get an id that is taken.
# The Go SQLite driver stored the bcrypt hashes as blobs; hex() reads blobs and text alike.
"${sqlite[@]}" -readonly -csv "$sqlite_file" \
	"SELECT id, hex(username), hex(email), hex(password), must_change_password FROM users ORDER BY id" |
	psql_db --single-transaction \
		-c "CREATE TEMP TABLE old_users (id BIGINT, username TEXT, email TEXT, password TEXT, must_change_password INTEGER) ON COMMIT DROP" \
		-c "\\copy old_users FROM pstdin WITH (FORMAT csv, FORCE_NOT_NULL (username, email, password))" \
		-c "INSERT INTO users (id, username, email, password, must_change_password)
			SELECT id, convert_from(decode(username, 'hex'), 'UTF8'), convert_from(decode(email, 'hex'), 'UTF8'),
				convert_from(decode(password, 'hex'), 'UTF8'), must_change_password
			FROM old_users ORDER BY id" \
		-c "SELECT setval(pg_get_serial_sequence('users', 'id'), max(id)) FROM users" \
		-c "DO \$\$ BEGIN
			IF (SELECT count(*) FROM users) <> $users THEN
				RAISE EXCEPTION 'not all % users arrived', $users;
			END IF;
		END \$\$" > /dev/null

copied=1
echo "Copied. The app is stopped: start it on PostgreSQL with 'docker compose up -d'"
