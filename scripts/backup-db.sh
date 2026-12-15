#!/usr/bin/env bash
# Backs up the PostgreSQL database of the compose db service on the database VM, and proves the
# backup works by restoring it into a scratch database. Run nightly by scripts/whoknows-backup.cron.
#
# Usage: backup-db.sh [backup-dir] [compose-dir]
#
# Restore a backup into the live database (stop the app first, it replaces all data). Drop
# schema_migrations before and run migrate after, so the list of applied migrations matches the
# restored tables (Docs/database/postgres_migration.md explains why):
#   docker compose exec -T db psql -U postgres -c "DROP TABLE IF EXISTS schema_migrations"
#   sudo cat whoknows-<timestamp>.dump | docker compose exec -T db pg_restore -h 127.0.0.1 \
#     -U postgres --clean --if-exists --no-owner --dbname postgres
#   docker compose run --rm migrate
set -euo pipefail
# Backups contain password hashes: readable by the owner only
umask 077

backup_dir="${1:-/var/backups/whoknows}"
compose_dir="${2:-/srv/whoknows}"
# compose needs the app's env file to load compose.yaml, also for commands on another service
export ENV_FILE="${ENV_FILE:-$compose_dir/.env}"

# Nothing here reads this script's own input; "docker compose exec" would otherwise swallow it
exec < /dev/null

mkdir -p -- "$backup_dir"
backup_dir=$(realpath -e -- "$backup_dir")
cd -- "$compose_dir"

# Runs a PostgreSQL client program inside the db container. 127.0.0.1 is trusted there, so no
# password is needed and none ends up in this script or in the cron file.
pg() {
	local program="$1"
	shift
	docker compose exec -T db "$program" -h 127.0.0.1 -U postgres "$@"
}

backup_file=$(mktemp "$backup_dir/whoknows-$(date -u +%Y%m%dT%H%M%SZ)-XXXXXX.dump")
check_db="backup_check_$$"
# If anything below fails, do not leave a broken backup file or the scratch database behind
trap 'rm -f -- "$backup_file"; pg dropdb --if-exists "$check_db"' EXIT

# pg_dump reads one consistent snapshot while the app keeps running. The custom format is
# compressed and is restored with pg_restore.
pg pg_dump --format=custom postgres > "$backup_file"

# A dump that cannot be restored is not a backup, so restore it for real, into a scratch
# database next to the live one, and check that the users are in it.
pg createdb "$check_db"
pg pg_restore --exit-on-error --no-owner --dbname "$check_db" < "$backup_file"
users=$(pg psql --no-psqlrc -At -d "$check_db" -c "SELECT count(*) FROM users")
pg dropdb "$check_db"
# No users means the database was wiped or recreated. Fail loudly instead of filling the folder
# with "verified" empty backups while the cleanup job deletes the good ones.
if [ "$users" -eq 0 ]; then
	echo "The restored backup has no users: not keeping it" >&2
	exit 1
fi

trap - EXIT
printf 'Backup verified (restored %s users): %s\n' "$users" "$backup_file"
