#!/usr/bin/env bash
# Run the installed CLI, real persistent service, and SDK stdio client.
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
tmp="$(mktemp -d)"
pid=""
cleanup() {
  if [[ -n "$pid" ]]; then
    kill "$pid" 2>/dev/null || true
    wait "$pid" 2>/dev/null || true
  fi
  rm -rf -- "$tmp"
}
trap cleanup EXIT
unset STEPHARBOR_TOKEN
export STEPHARBOR_URL=http://127.0.0.1:18787
bash "$root/scripts/install-ai.sh" "$tmp/install"
# A second install must never overwrite the token or existing installation.
if bash "$root/scripts/install-ai.sh" "$tmp/install"; then
  echo "unexpected overwrite" >&2
  exit 1
fi
"$tmp/install/stepharbor" serve -listen 127.0.0.1:18787 >"$tmp/service.log" 2>&1 &
pid=$!
ready=false
for (( i=0; i<100; i++ )); do
  if ! kill -0 "$pid" 2>/dev/null; then
    cat "$tmp/service.log" >&2
    exit 1
  fi
  if printf '%s' '{"operation":"list"}' | "$tmp/install/stepharbor" call >"$tmp/list.json" 2>/dev/null; then
    ready=true
    break
  fi
  sleep 0.1
done
if [[ "$ready" != true ]]; then
  cat "$tmp/service.log" >&2
  exit 1
fi
python3 - "$tmp/list.json" <<'PY'
import json
import sys
with open(sys.argv[1]) as f:
    data = json.load(f)["data"]
assert {x["name"] for x in data} == {"double", "sum"}, data
PY
export STEPHARBOR_E2E_MCP="$tmp/install/stepharbor-mcp"
(cd "$root/plugins/mcp" && go test -race -count=1 -run '^TestInstalledMCP$' -v .)
# A run created via MCP is visible through the ordinary CLI.
printf '%s' '{"operation":"result","capability":"sum","run_id":"e2e-graph"}' | "$tmp/install/stepharbor" call > "$tmp/result.json"
python3 - "$tmp/result.json" <<'PY'
import json
import sys
with open(sys.argv[1]) as f:
    data = json.load(f)["data"]
assert data["Values"]["b"] == 3, data
PY

# Optional upstream DeepSeek client integration; no model credentials required.
if [[ "${STEPHARBOR_EVAL_DEEPSEEK:-0}" == 1 ]]; then
  bash "$root/plugins/harness/deepseek/run-smoke.sh"
fi

# Optional real-model evaluation uses the same fresh service; never pull a
# model automatically or send private data. Ollama must already be running.
if [[ -n "${STEPHARBOR_EVAL_MODEL:-}" ]]; then
  (cd "$root/plugins/mcp" && go test -count=1 -timeout=6m -run '^TestOllamaAgent$' -v .)
fi
