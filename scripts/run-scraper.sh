#!/usr/bin/env bash
# Runs the scraper once on the VM, then exits. With no flags it reads the search log and fetches
# the Wikipedia articles for the searches that found nothing. Flags are passed on to the scraper
# (see -h). The nightly workflow .github/workflows/scrape.yaml runs it the same way.
#
# Usage, from any directory (the script changes to /srv/whoknows, where compose.yaml is):
#   scripts/run-scraper.sh -dry-run                # show what it would fetch, write nothing
#   scripts/run-scraper.sh                         # the articles for the searches that found nothing
#   scripts/run-scraper.sh -seeds builtin          # the hand-picked list from 2026-12-15 instead
#   scripts/run-scraper.sh -h                      # all flags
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

# -T: no terminal when there is none to give, as in the nightly workflow's SSH session
tty_flag=()
[ -t 0 ] || tty_flag=(-T)
exec docker compose run --rm "${tty_flag[@]}" scraper "$@"
