#!/usr/bin/env bash
# Installs pinned versions of the Go quality tools into ./.bin (git-ignored),
# so every contributor and CI run uses identical linters and scanners.
set -euo pipefail

GOLANGCI_LINT_VERSION="v2.16.0"
GITLEAKS_VERSION="v8.30.1"
GOVULNCHECK_VERSION="v1.11.0"
ACTIONLINT_VERSION="v1.7.12"

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
bin="$root/.bin"
mkdir -p "$bin"

if ! command -v go >/dev/null 2>&1; then
  echo "error: Go is required (https://go.dev/dl/)" >&2
  exit 1
fi

install() {
  local pkg="$1" version="$2" name="$3"
  local stamp="$bin/.$name.version"
  if [[ -x "$bin/$name" && -f "$stamp" && "$(cat "$stamp")" == "$version" ]]; then
    echo "✓ $name $version"
    return
  fi
  echo "→ installing $name $version"
  GOBIN="$bin" go install "$pkg@$version"
  echo "$version" >"$stamp"
}

install github.com/golangci/golangci-lint/v2/cmd/golangci-lint "$GOLANGCI_LINT_VERSION" golangci-lint
install github.com/zricethezav/gitleaks/v8 "$GITLEAKS_VERSION" gitleaks
install golang.org/x/vuln/cmd/govulncheck "$GOVULNCHECK_VERSION" govulncheck
install github.com/rhysd/actionlint/cmd/actionlint "$ACTIONLINT_VERSION" actionlint

echo "Go tools ready in $bin"
