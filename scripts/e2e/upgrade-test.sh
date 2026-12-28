#!/usr/bin/env bash
# Upgrade test: does an installation of a previous release upgrade to this
# checkout? For each of the last two stable releases:
#
#   1. start a throwaway Postgres and NATS;
#   2. migrate the database with that release's published migrations image;
#   3. start that release's published api image and create a workspace, users,
#      monitors, a channel, a status page and an SLA through it;
#   4. stop it, run this checkout's migrations;
#   5. start this checkout's api, scheduler, alerter and status-page, and
#      compare everything with what the old release answered.
#
# Why images and the old API rather than SQL: the images are exactly what
# installations run, and only the old code writes rows (defaults, encryption
# envelopes, group membership, frozen SLA reports) the way real ones were
# written, without a copy of old schemas to maintain here. Pulling them costs
# less than building an old tag. Only the past is SQL (check results, state
# intervals, alerts; upgradecheck/seed.go, history): no API creates it.
#
# Usage: scripts/e2e/upgrade-test.sh [release...]     (e.g. 2.1.0)
#
# Without arguments the releases are the two newest stable git tags HEAD
# contains; when the checkout is itself a release (a tag on HEAD, clean
# tree), the two before it. Settings: E2E_PORT_BASE (default 17400),
# E2E_SKIP_BUILD=true (use bin/e2e as it is), E2E_LOG_DIR, E2E_WAIT_SECONDS.
#
# shellcheck source=scripts/e2e/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"

IMAGE_PREFIX="${E2E_IMAGE_PREFIX:-ghcr.io/yassinebenameur/probara}"
E2E_PORT_BASE="${E2E_PORT_BASE:-17400}"
POSTGRES_PORT="${E2E_POSTGRES_PORT:-$((E2E_PORT_BASE + 0))}"
NATS_PORT="${E2E_NATS_PORT:-$((E2E_PORT_BASE + 1))}"
NATS_MONITOR_PORT="${E2E_NATS_MONITOR_PORT:-$((E2E_PORT_BASE + 2))}"
OLD_API_PORT="${E2E_OLD_API_PORT:-$((E2E_PORT_BASE + 3))}"
API_PORT="${E2E_API_PORT:-$((E2E_PORT_BASE + 4))}"
API_METRICS_PORT="${E2E_API_METRICS_PORT:-$((E2E_PORT_BASE + 5))}"
SCHEDULER_PORT="${E2E_SCHEDULER_PORT:-$((E2E_PORT_BASE + 6))}"
SCHEDULER_METRICS_PORT="${E2E_SCHEDULER_METRICS_PORT:-$((E2E_PORT_BASE + 7))}"
ALERTER_PORT="${E2E_ALERTER_PORT:-$((E2E_PORT_BASE + 8))}"
ALERTER_METRICS_PORT="${E2E_ALERTER_METRICS_PORT:-$((E2E_PORT_BASE + 9))}"
STATUS_PAGE_PORT="${E2E_STATUS_PAGE_PORT:-$((E2E_PORT_BASE + 10))}"
STATUS_PAGE_METRICS_PORT="${E2E_STATUS_PAGE_METRICS_PORT:-$((E2E_PORT_BASE + 11))}"
E2E_PORTS="$POSTGRES_PORT $NATS_PORT $NATS_MONITOR_PORT $OLD_API_PORT $API_PORT $API_METRICS_PORT
  $SCHEDULER_PORT $SCHEDULER_METRICS_PORT $ALERTER_PORT $ALERTER_METRICS_PORT $STATUS_PAGE_PORT $STATUS_PAGE_METRICS_PORT"

previous_releases() {
  local current=""
  if [[ -z "$(git -C "$ROOT_DIR" status --porcelain)" ]]; then
    current="$(git -C "$ROOT_DIR" tag --points-at HEAD)"
  fi
  git -C "$ROOT_DIR" tag --list 'v*' --merged HEAD --sort=-v:refname |
    grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' | grep -vxF "${current:-none}" | head -n 2 | sed 's/^v//'
}

# The images are published for amd64 only; elsewhere Docker emulates them. CI
# waits for an image: a release's tag exists some minutes before its images.
pull_image() {
  docker image inspect "$1" >/dev/null 2>&1 && return
  say "pulling $1"
  local attempt
  for attempt in 1 2 3 4 5 6 7 8 9 10; do
    docker pull -q --platform linux/amd64 "$1" >/dev/null && return
    [[ -n "${CI:-}" && $attempt -lt 10 ]] || break
    sleep 30
  done
  die "cannot pull $1 (is that release published?)"
}

upgrade_from() {
  local release="$1" old="$E2E_PREFIX-old-api" port
  LOGS="$E2E_LOG_DIR/$release"
  mkdir -p "$LOGS"
  say "== upgrade from $release =="
  pull_image "$IMAGE_PREFIX-migrations:$release"
  pull_image "$IMAGE_PREFIX-api:$release"
  start_infra
  local container_db="postgres://probara:probara@postgres:5432/probara?sslmode=disable"

  say "applying the migrations of $release"
  docker run --rm --platform linux/amd64 --network "$E2E_NETWORK" -e POSTGRES_URL="$container_db" \
    "$IMAGE_PREFIX-migrations:$release" >"$LOGS/old-migrations.log" 2>&1 || die "the migrations of $release failed (old-migrations.log)"

  say "seeding through the api of $release"
  run_container old-api --platform linux/amd64 -p "127.0.0.1:$OLD_API_PORT:8080" \
    -e HTTP_PORT=8080 -e METRICS_PORT=9090 -e POSTGRES_URL="$container_db" -e NATS_URL=nats://nats:4222 \
    -e PROBARA_SECRETS_KEY="$SECRETS_KEY" -e ADMIN_JWT_SECRET="$JWT_SECRET" -e LOCAL_AI_DISABLED=true \
    "$IMAGE_PREFIX-api:$release"
  wait_for "the api of $release" http_ok "http://127.0.0.1:$OLD_API_PORT/readyz"
  PROBARA_SECRETS_KEY="$SECRETS_KEY" "$BIN_DIR/upgradecheck" seed -release "$release" -manifest "$LOGS/manifest.json" \
    -api "http://127.0.0.1:$OLD_API_PORT" -postgres "$POSTGRES_URL" || die "seeding $release failed"
  docker stop -t 10 "$old" >/dev/null

  say "applying this checkout's migrations"
  migrate_checkout

  say "starting this checkout's api, scheduler, alerter and status-page"
  start_service api "$API_PORT" "$API_METRICS_PORT"
  start_service scheduler "$SCHEDULER_PORT" "$SCHEDULER_METRICS_PORT" SCHEDULE_INTERVAL_SECONDS=1
  start_service alerter "$ALERTER_PORT" "$ALERTER_METRICS_PORT" ALERT_EVAL_INTERVAL_SECONDS=1
  start_service status-page "$STATUS_PAGE_PORT" "$STATUS_PAGE_METRICS_PORT"
  for port in "$API_PORT" "$SCHEDULER_METRICS_PORT" "$ALERTER_METRICS_PORT" "$STATUS_PAGE_PORT"; do
    wait_for "readiness on port $port" http_ok "http://127.0.0.1:$port/readyz"
  done

  say "comparing with what $release answered"
  PROBARA_SECRETS_KEY="$SECRETS_KEY" "$BIN_DIR/upgradecheck" verify -manifest "$LOGS/manifest.json" \
    -api "http://127.0.0.1:$API_PORT" -status-page "http://127.0.0.1:$STATUS_PAGE_PORT" -postgres "$POSTGRES_URL" \
    -migrations "$ROOT_DIR/shared/db/migrations" || die "upgrading from $release broke something (FAIL lines above)"
  stop_stack
}

e2e_init upgrade
releases=("$@")
if [[ ${#releases[@]} -eq 0 ]]; then
  while read -r release; do releases+=("$release"); done < <(previous_releases)
  [[ ${#releases[@]} -eq 2 ]] || die "expected two previous stable releases in the git tags, found: ${releases[*]-none} (shallow clone?)"
fi
say "upgrading from: ${releases[*]}"
build_binaries
for release in "${releases[@]}"; do upgrade_from "$release"; done
