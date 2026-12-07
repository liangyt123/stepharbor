#!/usr/bin/env bash
# Optional dependency installation in a disposable directory only.
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
repo="$(cd "$root/../../.." && pwd)"
tmp="$(mktemp -d)"
trap 'rm -rf -- "$tmp"' EXIT
cp "$root/package.json" "$root/guarded.mjs" "$root/smoke.mjs" "$root/host.mjs" "$tmp/"
(
  cd "$tmp"
  npm install --ignore-scripts --no-audit --no-fund
  node --check guarded.mjs
  node --check smoke.mjs
  node --check host.mjs
  timeout 90s node smoke.mjs
)
# Metadata-only fixture: the upstream tool validates paths but never executes
# this placeholder interpreter. This is not a Python runtime installation.
mkdir -p "$tmp/payload/dependencies/python/bin" "$tmp/payload/dependencies/python/lib/python3.12/site-packages"
touch "$tmp/payload/dependencies/python/bin/python3"
node -e 'process.stdout.write(JSON.stringify({desktopVersion:"test",platform:process.platform,arch:process.arch,python:"3.12.0",pythonPackages:{numpy:"2.2.0"}}))' > "$tmp/payload/runtime.json"
# Both official plugins are mounted in the same profile. No arbitrary install
# or model-controlled package, config, executable or endpoint.
python3 - "$tmp/profile.json" "$tmp/payload" "$STEPHARBOR_E2E_MCP" "$STEPHARBOR_URL" <<'PY'
import json
import sys
from pathlib import Path
path, payload, binary, url = sys.argv[1:]
Path(path).write_text(json.dumps({
    "plugins": [
        {"package": "@deepseek-ai/dsh-tool-workspace-dependencies", "config": {"source": payload}},
        {"package": "@deepseek-ai/dsh-mcp-client", "config": {
            "serverName": "stepharbor", "transport": "stdio",
            "command": binary, "args": [], "env": {"STEPHARBOR_URL": url},
            "startupTimeoutMs": 10000, "toolCallTimeoutMs": 5000,
            "failOnStartupError": True, "reconnect": {"enabled": False},
        }},
    ],
    "tools": ["load_workspace_dependencies", "mcp__stepharbor__list_workflows"],
}), encoding="utf-8")
PY
(
  cd "$repo"
  STEPHARBOR_DEEPSEEK_PROFILE="$tmp/profile.json" \
  STEPHARBOR_DEEPSEEK_NODE="$(command -v node)" \
  STEPHARBOR_DEEPSEEK_HOST="$tmp/host.mjs" \
  STEPHARBOR_DEEPSEEK_PAYLOAD="$tmp/payload" \
  go test -count=1 -timeout=2m -v ./plugins/harness/deepseek
)
