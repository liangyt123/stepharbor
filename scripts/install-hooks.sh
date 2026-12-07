#!/usr/bin/env bash
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
current=$(git config --get core.hooksPath || true)
if [[ -n "$current" && "$current" != .githooks ]]; then
  printf 'Existing core.hooksPath=%s; merge hooks manually before switching.\n' "$current" >&2
  exit 1
fi
if [[ -z "$current" ]]; then
  for hook in "$(git rev-parse --git-path hooks)"/*; do
    [[ -e "$hook" || -L "$hook" ]] || continue
    [[ "$hook" == *.sample ]] && continue
    printf 'Existing hook %s; merge hooks manually before switching.\n' "$hook" >&2
    exit 1
  done
fi
[[ -x .githooks/pre-commit ]] || { echo 'Missing executable .githooks/pre-commit' >&2; exit 1; }
git config --local core.hooksPath .githooks
printf 'Installed repository pre-commit hook.\n'
