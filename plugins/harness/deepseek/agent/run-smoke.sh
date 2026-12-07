#!/usr/bin/env bash
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
tmp="$(mktemp -d)"
trap 'rm -rf -- "$tmp"' EXIT
cp "$root/"{package.json,smoke.mjs} "$tmp/"
(
  cd "$tmp"
  npm install --ignore-scripts --no-audit --no-fund
  node --check smoke.mjs
  timeout 150s node smoke.mjs
)
