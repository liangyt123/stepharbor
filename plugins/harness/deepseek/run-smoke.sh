#!/usr/bin/env bash
# Optional dependency installation in a disposable directory only.
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
repo="$(cd "$root/../../.." && pwd)"
tmp="$(mktemp -d)"
trap 'rm -rf -- "$tmp"' EXIT
version=0.2.3-alpha.4
cp "$root/guarded.mjs" "$root/smoke.mjs" "$root/workspace-host.mjs" "$tmp/"
(
  cd "$tmp"
  printf '%s\n' '{"private":true,"type":"module"}' > package.json
  npm install --ignore-scripts --no-audit --no-fund --save-exact \
    "@deepseek-ai/dsh-session-data-persisted@$version" \
    "@deepseek-ai/dsh-session-projection@$version" \
    "@deepseek-ai/dsh-system-prompt@$version" \
    "@deepseek-ai/dsh-tools@$version" \
    "@deepseek-ai/dsh-tool-registry-native@$version" \
    "@deepseek-ai/dsh-mcp-client@$version" \
    "@deepseek-ai/dsh-tool-workspace-dependencies@$version"
  node --check guarded.mjs
  node --check smoke.mjs
  node --check workspace-host.mjs
  timeout 90s node smoke.mjs
)
# Metadata-only fixture: the upstream tool validates paths but never executes
# this placeholder interpreter. This is not a Python runtime installation.
mkdir -p "$tmp/payload/dependencies/python/bin" "$tmp/payload/dependencies/python/lib/python3.12/site-packages"
touch "$tmp/payload/dependencies/python/bin/python3"
node -e 'process.stdout.write(JSON.stringify({desktopVersion:"test",platform:process.platform,arch:process.arch,python:"3.12.0",pythonPackages:{numpy:"2.2.0"}}))' > "$tmp/payload/runtime.json"
(
  cd "$repo"
  STEPHARBOR_DEEPSEEK_NODE="$(command -v node)" \
  STEPHARBOR_DEEPSEEK_HOST="$tmp/workspace-host.mjs" \
  STEPHARBOR_DEEPSEEK_PAYLOAD="$tmp/payload" \
  go test -count=1 -timeout=2m -v ./plugins/harness/deepseek
)
