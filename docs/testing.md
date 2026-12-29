# Test suites and CI

Run Go commands from the repository root. `make test` keeps the complete suite
with race detection and coverage. `make test-unit` (or `go test -race -tags=unit
./...`) runs the fast suite without Docker, Chrome, or a collector binary.
The fast suite includes local HTTP servers and in-process protocol peers; it
does not require a running application stack.

External-service tests belong in `*_integration_test.go` files with
`//go:build !unit` before the package declaration. This excludes them only
when the `unit` tag is selected, preserving ordinary `go test ./...` behavior.
Keep shared assertions and pure fixture builders in ordinary `*_test.go`
files so both modes compile: a plain test calling a helper that lives in an
integration file builds under plain `go test` but not under `-tags=unit`.
`make lint` vets both modes and checks that every `*_integration_test.go`
carries the tag; CI runs the same checks. It then runs staticcheck, pinned in
the `Makefile`, with its default checks minus the ones `staticcheck.conf`
turns off with a reason. Suppress a single finding with
`//lint:ignore <check> <reason>`; staticcheck does not read `//nolint`. The
fast job runs without Docker, so a Docker-backed test in a plain file fails there. Nothing detects other
misclassified dependencies (Chrome, binaries, slow in-process peers), so
classify each test by the dependencies it needs. A test's security,
regression or contract purpose does not change its suite.

## Go jobs

`build-test.yml` runs formatting, full vetting and staticcheck, the fast suite,
and three complete package groups in parallel. The complete groups intentionally also
run their cheap tests; this avoids changing the default full-suite behavior.
`.github/workflows/scripts/ci.py packages` enumerates `go list ./...` and
assigns every package exactly once through a static path-prefix map
(`shard_for`); new top-level directories land in `platform`. Groups are not
balanced by timing, so move packages when one group's wall time drifts and
update this table with it:

| Group | Packages |
|---|---|
| `api` | API packages except dashboard and SLA services |
| `alerting-worker` | Alerter and worker packages, including SIPp and browser checks |
| `platform` | Scheduler, shared code, status pages, utilities, dashboard/SLA services and newly added roots |

Each full job uses `-race -count=1 -p 2` and a job-local PostgreSQL 16 service.
`PROBARA_TEST_POSTGRES_DSN` selects that service; `shared/testutil` creates,
migrates and drops a unique database per fixture. Test databases are isolated
even when packages execute concurrently. Local runs without the variable keep
using testcontainers. The database client integration test retains its own
container to exercise client startup independently. NATS and SIPp tests also
own their containers. Chrome must be installed for the worker group.

The SIPp test's `media/*` subtests (`TestSIPInvite_SIPpUAS_Integration`) place
test calls that exchange RTP with SIPp's `-rtp_echo` (echo with PCMU and PCMA,
TCP signalling, `audio`, `two_way`, and SIPp without the echo for the no-echo,
no-audio and measure-only outcomes). Each publishes an even UDP port P from
the host's `127.0.0.1` to the same port in the container, so the templated
answer SDP (`testdata/sipp/uas_echo.xml.tmpl`) can name `127.0.0.1:P`, and the
echo comes back through the daemon's loopback forwarder: Docker Desktop's on
macOS, `docker-proxy` (or DNAT and conntrack with `userland-proxy: false`) on
Linux. That needs a daemon publishing on the test host's own loopback, so a
remote `DOCKER_HOST` fails these subtests with a message naming the cause;
rootless Docker and Podman are not supported. Readiness also waits for SIPp's
media socket on a non-loopback container address and for a build that has
`-rtp_echo`. No subtest skips: the report's skip check covers subtests too.
One-way streams, loss and jitter are covered in process by `fakeMediaPeer`.

Go output is recorded as JSON in seven-day workflow artifacts, with failures
and package timings repeated in the step summary (failure detail is capped
at 512 KiB; the rest stays in the artifact). Missing Docker or Chrome
must fail the full suite rather than silently reduce coverage. The report
allows only these documented skips:

- `TestDumpPreviews`: opt-in email preview generation.
- `TestWritePreviewHTML`: opt-in status-page preview generation.
- `TestGeneratedConfigValidatesWithCollector`: run after
  `make build-collector-static` when changing collector configuration or wiring;
  CI does not build the collector as part of every application test run.

The fast job excludes the collector integration file entirely. Additional
dependency-related skips must be fixed or explicitly reviewed, not added to
the allow-list just to make CI pass.

Each full group uploads a separate atomic coverage profile. The aggregate
sums matching block counts and uploads one report with the existing Codecov
`main` flag. It requires all three profiles when every group passed; when one
failed it uploads whatever profiles exist, with a warning, before failing the
check. Fast-job coverage is
not uploaded a second time. `Go test (main module)` remains the stable required
Go check and verifies all Go groups without waiting for AI reproduction.
The existing frontend check names also remain unchanged. An unexpectedly
skipped, failed or cancelled dependency fails its aggregate check.

## End-to-end tests

`e2e.yml` runs two tests that start real processes from this checkout. Both
are scripts under `scripts/e2e/` that run the same way locally, next to a
development stack: containers, ports, database and credentials are their own
and are removed at the end, also after a failure or Ctrl-C. They need Docker;
local AI is off. The Go binaries are built into `bin/e2e` (once per workflow).

| Command | Proves |
|---|---|
| `make test-upgrade` | An installation of each of the last two stable releases upgrades to this checkout |
| `make test-browser` | The product works end to end in a browser, from first-admin setup to a public status page |

A failure prints the last lines of every service log and the directory that
holds the rest; CI uploads that directory as an artifact for seven days, with
Playwright's trace, screenshots and HTML report for the browser test. Shared
settings: `E2E_PORT_BASE` moves the ports (defaults 17400 and 17450; each port
also has its own variable, listed at the top of the script),
`E2E_SKIP_BUILD=true` reuses `bin/e2e`, `E2E_LOG_DIR` keeps the logs,
`E2E_WAIT_SECONDS` bounds each wait for a service to become ready.

**Upgrade test** (`upgrade-test.sh`, `upgradecheck/`). The previous release is
its published `migrations` and `api` images, so its own code writes the
workspace, users, monitors, channel, status page and issued SLA report; only
history (check results, state intervals, alerts) is inserted with SQL. After
this checkout's migrations and services take over, every object is read back
and compared with the old release's answer. New response fields are fine; a
changed or missing one fails. The test also expects the scheduler to dispatch
the old monitors and roll up the old results, the alerter to act on the old
open alert, stored secrets to decrypt and stay masked, and the public status
page to render. The releases come from the git tags: the two newest stable
ones HEAD contains, or the two before it when HEAD is itself a release and the
tree is clean. Name others as arguments: `scripts/e2e/upgrade-test.sh 2.1.0`.

When a release changes an API answer on purpose, name the field in the
snapshot's ignore list in `upgradecheck/seed.go`, with the reason. A new kind
of stored object belongs in the seed as soon as a stable release can create it.

**Browser test** (`browser-test.sh`, `web/e2e/`). Playwright drives a
production build of the operator UI: first administrator with a setup code,
sign-in, an HTTP monitor against a local target that turns up, its detail
page, a status page and its public view, sign-out; then the dashboard and the
monitors list at phone width without horizontal overflow. Console errors,
uncaught exceptions and CSP violations fail it. Selectors are roles and
labels, so a control without an accessible name is a bug to fix in the UI.
Needs Node from `.nvmrc`, `npm ci` in `web/`, and once
`npx playwright install --only-shell chromium` there. Arguments go to
Playwright (`scripts/e2e/browser-test.sh --headed` needs the full `chromium`
install). `E2E_SKIP_WEB_BUILD=true` reuses `web/.next`. `npm test`, the app's
typecheck and the Next build leave `web/e2e` out; check it with
`npx tsc --noEmit -p e2e`.

The workflow runs on pushes to `dev` and `main` and on pull requests that
touch more than docs or the website. Because of that path filter neither job
may be made a required check.

## Python and checkpoint validation

Install the existing hash-locked CPU test dependencies and pinned laya package
before running Python tests; synthetic model fixtures still need Torch and
laya. Generate the controlled dataset as described in `CLAUDE.md`.

`python -m pytest ai-service/tests
.github/workflows/scripts/test_local_ai_artifact.py -m 'not checkpoint'
--strict-markers -q -rs` runs the fast Python lane (`test_ci.py` runs in the
Go formatting job). The `checkpoint` marker in
`pytest.ini` identifies the committed LFS-head integrity test, real-base
composition test and bundled CPU inference test. Running pytest without `-m`
still selects both groups, with the existing real-model environment-variable
requirements. The checkpoint job pulls and verifies the actual heads/base,
reproduces the held-out CPU release gate unchanged, then runs
`-m checkpoint`; the gate runs first so a test failure cannot hide it.

The full checkpoint job runs on every push to `main`, and on PRs and pushes to
`dev` or `staging` that change AI source, dependencies, artifacts, shared AI
contracts, Helm, workflow helpers, or relevant packaging/startup and pytest
configuration files (`ai_validation_needed` in `ci.py`). A PR is compared with
its merge base, a push with the branch's previous head
(`github.event.before`), so every commit of the push counts. Unknown or
unavailable diffs trigger it conservatively: a new branch, or a force push
whose previous head is no longer an ancestor. Renames consider both old and
new paths. Other PRs and pushes still run the fast Python suite but can complete without repeating the unchanged model
evaluation. A semantic-release commit bumps the chart version under `helm/`,
so its push runs the job too. Selection happens inside an always-triggered
workflow; the final `Bundled CPU AI` check permits a skipped checkpoint job only when selection
explicitly says it is unnecessary. Release approval checks are not relaxed:
`release.yml` checks the committed approval itself on every release and does
not wait for this job, and every file that check reads selects the job.

Superseded PR runs are cancelled. Every push runs in its own concurrency
group, so protected-branch runs are never queued behind or cancelled by a
later push.
The two frontend jobs retain lint, type checking and production builds; the
operator UI also runs its existing TypeScript tests. Extended fuzzing and Go
benchmarks remain explicit local runs, separate from ordinary PR validation.

## Vulnerability scans

`vulnerability-scan.yml` runs `govulncheck` (pinned) on the Go module and
`npm audit` on the production dependencies of `web/` and `website/` (high and
critical only). It runs weekly on the default branch, on PRs that change
`go.mod`, `go.sum` or a frontend lockfile, and on manual dispatch. An advisory
published upstream therefore never fails an unrelated PR; keep these jobs out
of the required checks. `govulncheck` counts the standard library of the Go
toolchain in use, so an older local Go reports more than CI does.

## Deployment packaging

The `Release Compose and installer` job renders the
base Compose file and the release override (dummy values for every required
variable; nothing is pulled or started) and runs `scripts/test-install.sh`.
`helm-lint.yml` lints and renders the chart with the defaults, an ingress
with TLS, the chart-wide existing Secret and per-field existing Secrets, and
fails unless the migrations Job is a `post-install,pre-upgrade` hook in each.
