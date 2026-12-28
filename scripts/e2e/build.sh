#!/usr/bin/env bash
# Builds the Go binaries both end-to-end tests run, into bin/e2e.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."

# The toolchain go.mod names (its go line without a toolchain line), unless the
# caller chose one.
export GOTOOLCHAIN="${GOTOOLCHAIN:-$(awk '/^toolchain / { t = $2 } /^go / { g = "go" $2 } END { print t ? t : g }' go.mod)}"
mkdir -p bin/e2e
CGO_ENABLED=0 go build -o bin/e2e/ \
  ./api/cmd/api ./scheduler/cmd/scheduler ./worker/cmd/worker ./alerter/cmd/alerter \
  ./status-page/cmd/status-page ./cmd/migrate ./scripts/e2e/upgradecheck
