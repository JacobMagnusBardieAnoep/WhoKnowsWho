#!/usr/bin/env bash
# Flags users so they must choose a new password at their next visit.
#
# Usage: scripts/flag-compromised-users.sh <usernames-file | --all>
#   <usernames-file>   flag only the users listed in this file, one username per line
#                      (a CSV with a single column also works)
#   --all              flag every user, e.g. when the whole database has leaked
#   On the VM, first: export ENV_FILE=/srv/whoknows/.env
#
# Safe to run repeatedly: flagging a user who is already flagged changes nothing.
# Take a backup of the database first (scripts/backup-db.sh).
set -euo pipefail

if [ "$#" -ne 1 ]; then
	echo "Usage: $0 <usernames-file | --all>" >&2
	exit 1
fi
target="$1"

# Runs psql inside the compose db service; compose.yaml lives one directory above this script
psql_db() {
	docker compose --project-directory "$(dirname "$0")/.." exec -T db \
		psql -h 127.0.0.1 -U postgres -d postgres --no-psqlrc --quiet -v ON_ERROR_STOP=1 "$@"
}

if [ "$target" = "--all" ]; then
	psql_db < /dev/null -At -c "WITH flagged AS (UPDATE users SET must_change_password = 1 RETURNING 1)
		SELECT count(*) || ' user(s) flagged' FROM flagged"
	exit 0
fi

if [ ! -f "$target" ]; then
	echo "Usernames file not found: $target" >&2
	exit 1
fi

# The file is read into a temporary table first, so the usernames are data for the UPDATE and
# never become part of the SQL text. A line that is exactly \. would end the input for psql, so
# sed puts it in quotes: then it is read as a username like any other.
psql_db -At --single-transaction \
	-c "CREATE TEMP TABLE leaked (username TEXT) ON COMMIT DROP" \
	-c "\\copy leaked FROM pstdin WITH (FORMAT csv)" \
	-c "WITH flagged AS (UPDATE users SET must_change_password = 1 WHERE username IN (SELECT username FROM leaked) RETURNING 1)
		SELECT (SELECT count(*) FROM leaked) || ' username(s) read, ' || count(*) || ' user(s) flagged' FROM flagged" < <(sed 's/^\\\.$/"\\."/' "$target")
