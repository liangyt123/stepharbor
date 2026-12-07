#!/usr/bin/env bash
# Local mock-only demo; never opens an existing user database.
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
decision="${1:-yes}"
task="${2:-Research Go scheduling}"
if [[ $# -gt 2 || ( "$decision" != yes && "$decision" != no ) ]]; then
  echo 'Usage: bash examples/agent-harness/demo.sh [yes|no] [task]' >&2
  exit 2
fi
dir="$(mktemp -d)"
pid=""
cleanup() {
  if [[ -n "$pid" ]]; then
    kill -TERM "$pid" 2>/dev/null || true
    wait "$pid" 2>/dev/null || true
  fi
  rm -rf -- "$dir"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
cd "$root"
go build -o "$dir/agent" ./examples/agent-harness
export AGENT_DB="$dir/agent.db"
agent="$dir/agent"
start() { "$agent" serve >>"$dir/server.log" 2>&1 & pid=$!; }
stop() { kill -TERM "$pid"; wait "$pid"; pid=""; }
retry() {
  local n
  for n in $(seq 1 150); do
    if "$@"; then return 0; fi
    if ! kill -0 "$pid" 2>/dev/null; then break; fi
    sleep 0.2
  done
  cat "$dir/server.log" >&2
  return 1
}
# Finish schema setup before starting any concurrent process.
if ! "$agent" enqueue demo-1 "$task" >"$dir/server.log" 2>&1; then
  cat "$dir/server.log" >&2
  exit 1
fi
start
retry grep -q 'approval requested: job=[0-9a-f]\{64\} key=' "$dir/server.log"
key="$(sed -n 's/.*approval requested: job=[0-9a-f]\{64\} key=\([^ ]*\).*/\1/p' "$dir/server.log" | head -n1)"
test -n "$key"
echo "Approval requested; restarting worker before mock decision: $decision" >&2
stop
"$agent" approve demo-1 "$key" "$decision"
expected=completed
count=2
if [[ "$decision" == no ]]; then expected=denied; count=1; fi
"$agent" result demo-1 >"$dir/result.json"
python3 -c 'import json,sys; r=json.load(sys.stdin); sys.exit(not (r["Status"]==sys.argv[1] and len(r["History"])==int(sys.argv[2])))' "$expected" "$count" <"$dir/result.json"
cat "$dir/result.json"
echo "SERVICE_SMOKE agent-harness passed ($decision)"
