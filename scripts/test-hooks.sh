#!/usr/bin/env bash
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
mkdir -p "$tmp/.githooks" "$tmp/scripts"
cp "$root/.githooks/pre-commit" "$tmp/.githooks/"
cp "$root/scripts/install-hooks.sh" "$tmp/scripts/"
cd "$tmp"
git init -q
git config user.name 'Hook test'
git config user.email 'hook-test@example.invalid'
git config core.hooksPath other
if bash scripts/install-hooks.sh; then
  echo 'Unexpected replacement of existing hooksPath' >&2
  exit 1
fi
git config --unset core.hooksPath
bash scripts/install-hooks.sh
bash scripts/install-hooks.sh
git add .githooks scripts
git commit -qm setup
printf 'package x\nfunc f( ){ }\n' > 'a b.go'
git add 'a b.go'
gofmt -w 'a b.go'
if git commit -qm bad; then
  echo 'Unformatted staged contents were accepted' >&2
  exit 1
fi
git add 'a b.go'
git commit -qm formatted
printf 'package x\nfunc f( ){ }\n' > 'a b.go'
printf 'note\n' > note.txt
git add note.txt
git commit -qm 'ignore unstaged Go changes'
printf 'package x\nfunc {\n' > 'a b.go'
git add 'a b.go'
if git commit -qm invalid; then
  echo 'Invalid Go syntax was accepted' >&2
  exit 1
fi
echo 'Pre-commit hook regression tests passed.'
