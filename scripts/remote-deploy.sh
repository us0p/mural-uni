#!/bin/bash
# Server-side entry point for the CD workflow (.github/workflows/cd.yml).
#
# It is the forced command of the deploy key in ~deploy/.ssh/authorized_keys:
#   command="/opt/mural-uni/scripts/remote-deploy.sh",restrict ssh-ed25519 AAAA... github-actions-deploy
# so whatever the client asks to run arrives here as SSH_ORIGINAL_COMMAND and
# the key can do nothing else. The only accepted input is a full commit id
# that is already on origin/main; this script checks it out and runs deploy.sh.
#
# Everything is inside main() and the script exits right after calling it:
# the checkout below replaces this very file, and bash would otherwise keep
# reading the new version from the old offset.
set -euo pipefail

main() {
  local repo_dir sha previous lock
  repo_dir="$(cd "$(dirname "$(readlink -f "$0")")/.." && pwd)"
  sha="${SSH_ORIGINAL_COMMAND:-${1:-}}"

  if ! [[ "$sha" =~ ^[0-9a-f]{40}$ ]]; then
    echo "remote-deploy: expected a 40-character commit id, got: ${sha:0:80}" >&2
    exit 2
  fi

  lock="${XDG_RUNTIME_DIR:-/tmp}/mural-deploy.lock"
  exec 9>"$lock"
  if ! flock -n 9; then
    echo "remote-deploy: another deploy is running" >&2
    exit 3
  fi

  cd "$repo_dir"
  git fetch --quiet origin main
  if ! git merge-base --is-ancestor "$sha" origin/main; then
    echo "remote-deploy: $sha is not on origin/main; refusing" >&2
    exit 4
  fi
  if ! git diff --quiet HEAD --; then
    echo "remote-deploy: tracked files in $repo_dir have local changes; refusing" >&2
    git status --short >&2
    exit 5
  fi

  previous="$(git rev-parse HEAD)"
  echo "remote-deploy: $previous -> $sha"
  git checkout --quiet --detach "$sha"

  if ! ./deploy.sh; then
    echo "remote-deploy: deploy of $sha failed." >&2
    echo "remote-deploy: to roll back, run on the server:" >&2
    echo "  cd $repo_dir && scripts/remote-deploy.sh $previous" >&2
    exit 1
  fi
  echo "remote-deploy: $sha is live"
}

main "$@"
exit
