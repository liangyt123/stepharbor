#!/usr/bin/env bash
# Optional dependency installation in a disposable directory only.
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
tmp="$(mktemp -d)"
trap 'rm -rf -- "$tmp"' EXIT
version=0.2.3-alpha.4
cp "$root/guarded.mjs" "$root/smoke.mjs" "$tmp/"
(
  cd "$tmp"
  printf '%s\n' '{"private":true,"type":"module"}' > package.json
  npm install --ignore-scripts --no-audit --no-fund --save-exact \
    "@deepseek-ai/dsh-session-data-persisted@$version" \
    "@deepseek-ai/dsh-session-projection@$version" \
    "@deepseek-ai/dsh-system-prompt@$version" \
    "@deepseek-ai/dsh-tools@$version" \
    "@deepseek-ai/dsh-tool-registry-native@$version" \
    "@deepseek-ai/dsh-mcp-client@$version"
  node --check guarded.mjs
  node --check smoke.mjs
  timeout 90s node smoke.mjs
)
