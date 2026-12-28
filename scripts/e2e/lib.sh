# Shared by upgrade-test.sh and browser-test.sh (sourced, not run): throwaway
# containers and local service processes that are always removed, waits on
# conditions, and the logs of everything on failure. Bash 3.2 (macOS) safe.

set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
BIN_DIR="$ROOT_DIR/bin/e2e"
# Kept when set (CI uploads it) or when the test fails.
E2E_LOG_DIR="${E2E_LOG_DIR:-}"
# Seconds any single wait may take.
E2E_WAIT_SECONDS="${E2E_WAIT_SECONDS:-90}"

E2E_PIDS=()
E2E_CONTAINERS=()
E2E_NETWORK=""
E2E_STARTED=$SECONDS

say() { printf '[%3ds] %s\n' "$((SECONDS - E2E_STARTED))" "$*"; }
die() { echo "FAILED: $*" >&2; exit 1; }

e2e_init() {
  E2E_NAME="$1"
  E2E_PREFIX="probara-e2e-$1-$$"
  KEEP_LOGS=1
  if [[ -z "$E2E_LOG_DIR" ]]; then
    KEEP_LOGS=0
    E2E_LOG_DIR="$(mktemp -d "${TMPDIR:-/tmp}/$E2E_PREFIX.XXXXXX")"
  fi
  mkdir -p "$E2E_LOG_DIR"
  E2E_LOG_DIR="$(cd "$E2E_LOG_DIR" && pwd)"
  LOGS="$E2E_LOG_DIR"
  trap e2e_exit EXIT
  trap 'exit 130' INT
  trap 'exit 143' TERM
  docker info >/dev/null 2>&1 || die "Docker is not running"
  local port
  for port in $E2E_PORTS; do
    if (exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null; then
      die "port $port is in use; set E2E_PORT_BASE (now $E2E_PORT_BASE) to a free range"
    fi
  done
  # One key and one set of credentials for every service of a run.
  SECRETS_KEY="$(openssl rand -base64 32)"
  JWT_SECRET="$(openssl rand -hex 32)"
  INTERNAL_TOKEN="$(openssl rand -hex 32)"
}

e2e_exit() {
  local status=$?
  trap - EXIT
  # The rest of the clean-up must run whatever happens, a second Ctrl-C too.
  trap '' INT TERM
  set +e
  if [[ $status -ne 0 ]]; then dump_logs; fi
  stop_stack
  if [[ $status -ne 0 ]]; then
    echo "$E2E_NAME test FAILED after $((SECONDS - E2E_STARTED))s. Logs: $E2E_LOG_DIR" >&2
  else
    say "$E2E_NAME test passed"
    [[ $KEEP_LOGS -eq 1 ]] || rm -rf "$E2E_LOG_DIR"
  fi
  exit "$status"
}

dump_logs() {
  local file name
  for name in ${E2E_CONTAINERS[@]+"${E2E_CONTAINERS[@]}"}; do
    docker logs "$name" >"$LOGS/${name#"$E2E_PREFIX-"}.log" 2>&1
  done
  for file in "$LOGS"/*.log; do
    [[ -s "$file" ]] || continue
    if [[ -n "${GITHUB_ACTIONS:-}" ]]; then echo "::group::$(basename "$file")"; else echo; fi
    echo "===== $(basename "$file") (last 40 lines) ====="
    tail -n 40 "$file" | cut -c1-600
    if [[ -n "${GITHUB_ACTIONS:-}" ]]; then echo "::endgroup::"; fi
  done
  echo
}

# Stops everything this run started and forgets it, so that a test can bring
# up several stacks one after the other.
stop_stack() {
  local pid name deadline=$((SECONDS + 15))
  for pid in ${E2E_PIDS[@]+"${E2E_PIDS[@]}"}; do kill "$pid" 2>/dev/null || true; done
  for pid in ${E2E_PIDS[@]+"${E2E_PIDS[@]}"}; do
    while kill -0 "$pid" 2>/dev/null && ((SECONDS < deadline)); do sleep 0.1; done
    kill -9 "$pid" 2>/dev/null || true
    wait "$pid" 2>/dev/null || true
  done
  for name in ${E2E_CONTAINERS[@]+"${E2E_CONTAINERS[@]}"}; do docker rm -fv "$name" >/dev/null 2>&1 || true; done
  [[ -z "$E2E_NETWORK" ]] || docker network rm "$E2E_NETWORK" >/dev/null 2>&1 || true
  E2E_PIDS=() E2E_CONTAINERS=() E2E_NETWORK=""
}

# wait_for <what> <command...>: polls the command until it succeeds. Fails at
# once when a service of this run has exited.
wait_for() {
  local what="$1" deadline=$((SECONDS + E2E_WAIT_SECONDS)) pid
  shift
  until "$@" >/dev/null 2>&1; do
    for pid in ${E2E_PIDS[@]+"${E2E_PIDS[@]}"}; do
      kill -0 "$pid" 2>/dev/null || die "a service exited while waiting for $what"
    done
    ((SECONDS < deadline)) || die "$what: not ready within ${E2E_WAIT_SECONDS}s"
    sleep 0.2
  done
}

http_ok() { curl -fsS -m 3 -o /dev/null "$1"; }

# run_container <name> <docker run arguments...>
run_container() {
  local name="$E2E_PREFIX-$1"
  shift
  E2E_CONTAINERS+=("$name")
  docker run -d --name "$name" --network "$E2E_NETWORK" "$@" >/dev/null
}

# Postgres and NATS, the versions docker-compose.yml runs, on a network of
# their own; the database lives in memory and goes with its container.
start_infra() {
  E2E_NETWORK="$E2E_PREFIX"
  docker network create "$E2E_NETWORK" >/dev/null
  run_container postgres --network-alias postgres -p "127.0.0.1:$POSTGRES_PORT:5432" \
    -e POSTGRES_USER=probara -e POSTGRES_PASSWORD=probara -e POSTGRES_DB=probara \
    --tmpfs /var/lib/postgresql/data postgres:16-alpine -c fsync=off
  run_container nats --network-alias nats -p "127.0.0.1:$NATS_PORT:4222" -p "127.0.0.1:$NATS_MONITOR_PORT:8222" \
    nats:2.14-alpine -js -m 8222
  # Over TCP: the image's first-start server listens on its socket only.
  wait_for "Postgres" docker exec "$E2E_PREFIX-postgres" pg_isready -q -h 127.0.0.1 -U probara
  wait_for "NATS" http_ok "http://127.0.0.1:$NATS_MONITOR_PORT/healthz"
  POSTGRES_URL="postgres://probara:probara@127.0.0.1:$POSTGRES_PORT/probara?sslmode=disable"
  NATS_URL="nats://127.0.0.1:$NATS_PORT"
}

migrate_checkout() {
  POSTGRES_URL="$POSTGRES_URL" MIGRATIONS_PATH="$ROOT_DIR/shared/db/migrations" \
    "$BIN_DIR/migrate" >"$LOGS/migrate.log" 2>&1 || die "this checkout's migrations failed (migrate.log)"
}

# start_process <name> <directory> <command...>, logging to <name>.log.
start_process() {
  local name="$1" dir="$2"
  shift 2
  (cd "$dir" && exec "$@") >"$LOGS/$name.log" 2>&1 </dev/null &
  E2E_PIDS+=($!)
}

# start_service <name> <http port> <metrics port> [VAR=value...]: a binary of
# this checkout with a clean environment, so that nothing from the caller's
# shell (SMTP, local AI, another database) reaches it. The working directory
# matters: the api looks for shared/db/migrations.
start_service() {
  local name="$1" http="$2" metrics="$3"
  shift 3
  start_process "$name" "$ROOT_DIR" env -i PATH="$PATH" HOME="$HOME" TMPDIR="${TMPDIR:-/tmp}" \
    HTTP_PORT="$http" METRICS_PORT="$metrics" LOG_LEVEL=info \
    POSTGRES_URL="$POSTGRES_URL" NATS_URL="$NATS_URL" PROBARA_SECRETS_KEY="$SECRETS_KEY" \
    LOCAL_AI_DISABLED=true AI_TRIAGE_ENABLED=false \
    ADMIN_JWT_SECRET="$JWT_SECRET" STATUS_PAGE_SESSION_SECRET="$JWT_SECRET" \
    STATUS_PAGE_INTERNAL_TOKEN="$INTERNAL_TOKEN" STATUS_PAGE_INTERNAL_API_URL="http://127.0.0.1:$API_PORT" \
    STATUS_PAGE_BASE_URL="http://127.0.0.1:$STATUS_PAGE_PORT" \
    SYNTHETIC_BROWSER_ARTIFACTS_DIR="$E2E_LOG_DIR/artifacts" \
    "$@" "$BIN_DIR/$name"
}

build_binaries() {
  if [[ "${E2E_SKIP_BUILD:-false}" == "true" ]]; then
    [[ -x "$BIN_DIR/api" ]] || die "E2E_SKIP_BUILD=true, but $BIN_DIR has no binaries (scripts/e2e/build.sh)"
    return
  fi
  say "building the Go binaries"
  "$ROOT_DIR/scripts/e2e/build.sh"
}
