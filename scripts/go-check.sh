#!/usr/bin/env bash
# Full Go quality gate (pre-push and CI): format check, lint + gosec, tests with
# the race detector, and dependency vulnerability scan.
set -euo pipefail

root="$(git rev-parse --show-toplevel)"
bin="$root/.bin"
cd "$root/college-api-go"

"$bin/golangci-lint" fmt --config "$root/.golangci.yml" --diff ./...
"$bin/golangci-lint" run --config "$root/.golangci.yml" ./...
go test -race -count=1 ./...
if [ "${SKIP_INTEGRATION:-}" != "1" ] && docker info >/dev/null 2>&1; then
  go test -race -count=1 -tags integration ./internal/adapter/postgres/... ./internal/infrastructure/migrate/...
else
  echo "go-check: skipping integration tests (no Docker or SKIP_INTEGRATION=1)" >&2
fi
"$bin/govulncheck" ./...
