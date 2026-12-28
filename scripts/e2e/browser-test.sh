#!/usr/bin/env bash
# Browser smoke test: the operator UI (production build) and the services it
# needs, driven by Playwright (web/e2e). Everything starts empty on ports of
# its own, so it runs next to a development stack.
#
# Usage: scripts/e2e/browser-test.sh [playwright test arguments...]
#
# Settings: E2E_PORT_BASE (default 17450), E2E_SKIP_BUILD=true (use bin/e2e as
# it is), E2E_SKIP_WEB_BUILD=true (use web/.next as it is), E2E_LOG_DIR,
# E2E_WAIT_SECONDS. Needs Node (.nvmrc), web/node_modules, and once
# `npx playwright install --only-shell chromium` in web/.
#
# shellcheck source=scripts/e2e/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"

E2E_PORT_BASE="${E2E_PORT_BASE:-17450}"
POSTGRES_PORT="${E2E_POSTGRES_PORT:-$((E2E_PORT_BASE + 0))}"
NATS_PORT="${E2E_NATS_PORT:-$((E2E_PORT_BASE + 1))}"
NATS_MONITOR_PORT="${E2E_NATS_MONITOR_PORT:-$((E2E_PORT_BASE + 2))}"
WEB_PORT="${E2E_WEB_PORT:-$((E2E_PORT_BASE + 3))}"
API_PORT="${E2E_API_PORT:-$((E2E_PORT_BASE + 4))}"
API_METRICS_PORT="${E2E_API_METRICS_PORT:-$((E2E_PORT_BASE + 5))}"
SCHEDULER_PORT="${E2E_SCHEDULER_PORT:-$((E2E_PORT_BASE + 6))}"
SCHEDULER_METRICS_PORT="${E2E_SCHEDULER_METRICS_PORT:-$((E2E_PORT_BASE + 7))}"
WORKER_PORT="${E2E_WORKER_PORT:-$((E2E_PORT_BASE + 8))}"
WORKER_METRICS_PORT="${E2E_WORKER_METRICS_PORT:-$((E2E_PORT_BASE + 9))}"
STATUS_PAGE_PORT="${E2E_STATUS_PAGE_PORT:-$((E2E_PORT_BASE + 10))}"
STATUS_PAGE_METRICS_PORT="${E2E_STATUS_PAGE_METRICS_PORT:-$((E2E_PORT_BASE + 11))}"
# The endpoint the created monitor checks; the test itself serves it.
TARGET_PORT="${E2E_TARGET_PORT:-$((E2E_PORT_BASE + 12))}"
E2E_PORTS="$POSTGRES_PORT $NATS_PORT $NATS_MONITOR_PORT $WEB_PORT $API_PORT $API_METRICS_PORT $SCHEDULER_PORT
  $SCHEDULER_METRICS_PORT $WORKER_PORT $WORKER_METRICS_PORT $STATUS_PAGE_PORT $STATUS_PAGE_METRICS_PORT $TARGET_PORT"

WEB_DIR="$ROOT_DIR/web"

build_web() {
  if [[ "${E2E_SKIP_WEB_BUILD:-false}" != "true" ]]; then
    say "building the operator UI"
    # Pinned, because NEXT_PUBLIC_* values are compiled into the bundle and a
    # developer's shell or web/.env.local could aim it at another stack.
    (cd "$WEB_DIR" && NEXT_PUBLIC_API_URL=/api NEXT_PUBLIC_STATUS_PAGE_URL='' NEXT_TELEMETRY_DISABLED=1 npm run build) >"$LOGS/web-build.log" 2>&1 || die "next build failed (web-build.log)"
  fi
  # The standalone server, as in web/Dockerfile. Next nests it under web/ when
  # it takes the repository (which has a lockfile too) for the root.
  WEB_SERVER="$WEB_DIR/.next/standalone"
  [[ -f "$WEB_SERVER/server.js" ]] || WEB_SERVER="$WEB_SERVER/web"
  [[ -f "$WEB_SERVER/server.js" ]] || die "no standalone server in web/.next (E2E_SKIP_WEB_BUILD without a build?)"
  rm -rf "$WEB_SERVER/.next/static"
  cp -R "$WEB_DIR/.next/static" "$WEB_SERVER/.next/static"
}

e2e_init browser
[[ -x "$WEB_DIR/node_modules/.bin/playwright" ]] || die "Playwright is not installed: run npm ci in web/"
build_binaries
build_web

say "starting the stack"
start_infra
migrate_checkout
SETUP_CODE="$(openssl rand -hex 10)"
start_service api "$API_PORT" "$API_METRICS_PORT" BOOTSTRAP_SETUP_CODE="$SETUP_CODE"
start_service scheduler "$SCHEDULER_PORT" "$SCHEDULER_METRICS_PORT" SCHEDULE_INTERVAL_SECONDS=1
start_service worker "$WORKER_PORT" "$WORKER_METRICS_PORT"
start_service status-page "$STATUS_PAGE_PORT" "$STATUS_PAGE_METRICS_PORT"
start_process web "$WEB_SERVER" env -i PATH="$PATH" HOME="$HOME" NODE_ENV=production \
  PORT="$WEB_PORT" HOSTNAME=127.0.0.1 API_PROXY_TARGET="http://127.0.0.1:$API_PORT" \
  STATUS_PAGE_BASE_URL="http://127.0.0.1:$STATUS_PAGE_PORT" node server.js
for port in "$API_PORT" "$SCHEDULER_METRICS_PORT" "$WORKER_METRICS_PORT" "$STATUS_PAGE_PORT"; do
  wait_for "readiness on port $port" http_ok "http://127.0.0.1:$port/readyz"
done
wait_for "the operator UI" http_ok "http://127.0.0.1:$WEB_PORT/login"

say "running Playwright"
(cd "$WEB_DIR" && E2E_BASE_URL="http://127.0.0.1:$WEB_PORT" E2E_STATUS_PAGE_URL="http://127.0.0.1:$STATUS_PAGE_PORT" \
  E2E_TARGET_PORT="$TARGET_PORT" E2E_SETUP_CODE="$SETUP_CODE" E2E_OUTPUT_DIR="$E2E_LOG_DIR" \
  npx --no-install playwright test --config e2e/playwright.config.ts "$@") || die "the browser test failed"
