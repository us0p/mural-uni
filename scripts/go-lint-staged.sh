#!/usr/bin/env bash
# Called by lint-staged with the staged .go files. Formats them in place, then
# lints every package that contains a staged file (linters need whole packages).
set -euo pipefail

root="$(git rev-parse --show-toplevel)"
lint="$root/.bin/golangci-lint"
config="$root/.golangci.yml"

if [[ ! -x "$lint" ]]; then
  echo "golangci-lint not found. Run ./scripts/install-go-tools.sh" >&2
  exit 1
fi

declare -A modules=()
for file in "$@"; do
  dir="$(dirname "$file")"
  mod="$dir"
  while [[ "$mod" != "/" && ! -f "$mod/go.mod" ]]; do mod="$(dirname "$mod")"; done
  [[ -f "$mod/go.mod" ]] || continue
  modules["$mod"]+="./$(realpath --relative-to="$mod" "$dir") "
done

status=0
for mod in "${!modules[@]}"; do
  # shellcheck disable=SC2086 # word-splitting the package list is intended
  pkgs=$(printf '%s\n' ${modules[$mod]} | sort -u | tr '\n' ' ')
  (
    cd "$mod"
    # shellcheck disable=SC2086
    "$lint" fmt --config "$config" $pkgs
    # shellcheck disable=SC2086
    "$lint" run --config "$config" $pkgs
  ) || status=1
done
exit "$status"
