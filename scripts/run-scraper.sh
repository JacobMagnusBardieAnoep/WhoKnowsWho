#!/usr/bin/env bash
# Runs the scraper once on the VM: fetches the pages in backend/cmd/scraper/seeds.txt and stores
# them in the database, then exits. Flags are passed on to the scraper (see -h).
#
# Usage, from /srv/whoknows (compose.yaml is there):
#   scripts/run-scraper.sh -dry-run                     # fetch and print, write nothing
#   scripts/run-scraper.sh                              # the seed pages only
#   scripts/run-scraper.sh -max-pages 50 -depth 1       # seeds plus links on them, 50 pages at most
#   scripts/run-scraper.sh -h                           # all flags
set -euo pipefail

compose_dir="${COMPOSE_DIR:-/srv/whoknows}"
# compose needs the app's env file to load compose.yaml, also for commands on another service
export ENV_FILE="${ENV_FILE:-$compose_dir/.env}"
cd -- "$compose_dir"

# Use the image the app is running, so compose does not try to build one (the VM has no source
# code) and the scraper is the version that was deployed
app_container=$(docker compose ps -q app)
if [ -z "$app_container" ]; then
	echo "run-scraper: the app container is not running, so there is no image to use" >&2
	exit 1
fi
APP_IMAGE=$(docker inspect --format '{{.Config.Image}}' "$app_container")
export APP_IMAGE

exec docker compose run --rm scraper "$@"
