#!/usr/bin/env bash
# Independent backend jobs are parallel; variants within each runner are
# deliberately sequential and reverse order on the second repetition.
set -euo pipefail
backend="${1:?backend required}"
case "$backend" in sqlite|postgres|mysql|redis) ;; *) exit 2;; esac
repo="$(git rev-parse --show-toplevel)"
base="${STEPHARBOR_AB_BASE:-6f8e6a639460c39c8395a87432ad485ac5077167}"
head="$(git rev-parse HEAD)"
scope="${STEPHARBOR_AB_SCOPE:-quick}"
case "$scope" in quick|full) ;; *) exit 2;; esac
out="$repo/ab-results"
mkdir -p "$out"
tmp="$(mktemp -d)"
cleanup() {
  git -C "$repo" worktree remove --force "$tmp/base" >/dev/null 2>&1 || true
  git -C "$repo" worktree remove --force "$tmp/gorm" >/dev/null 2>&1 || true
  rm -rf "$tmp"
}
trap cleanup EXIT
git worktree add --detach "$tmp/base" "$base"
if [[ "$scope" == full && "$backend" != redis ]]; then
git worktree add --detach "$tmp/gorm" "$head"
# A one-variable diagnostic only: use the previous GORM Exec path for
# precisely the same SQL. Do not modify production code or the checkout.
python3 - "$tmp/gorm/plugins/storage/gorm/fenced_sql.go" <<'PY'
from pathlib import Path
import sys
p = Path(sys.argv[1])
s = p.read_text()
needle = 'if tx.Error!=nil{return 0,tx.Error}'
assert s.count(needle) == 1
s = s.replace(needle, 'if tx.Error!=nil{return 0,tx.Error}\n\tif true { r:=tx.Exec(query,args...);return r.RowsAffected,r.Error }')
p.write_text(s)
PY
fi
printf 'backend=%s\nbase=%s\nhead=%s\nGOMAXPROCS=%s\n' "$backend" "$base" "$head" "${GOMAXPROCS:-default}" > "$out/environment.txt"
go version >> "$out/environment.txt"
lscpu >> "$out/environment.txt"
if [[ "$backend" == redis ]]; then
  specs=('agent-harness:TestAgentHarnessScenario')
  modes=(base current batch direct shards hybrid)
else
  specs=('activity-task:TestActivitySQLScenario' 'voice-room:TestVoiceRoomSQLScenario' 'postmatch:TestPostmatchSQLScenario' 'agent-harness:TestAgentHarnessScenario')
  modes=(base current batch no-advance no-effects direct shards hybrid gorm)
fi
if [[ "$scope" == quick ]]; then modes=(base current); fi
# Compile all binaries before starting measurements. Each invocation has
# fresh fixtures, no other variant on the same runner, and no pprof.
for version in base current gorm; do
  if [[ "$version" == gorm && ( "$backend" == redis || "$scope" != full ) ]]; then continue; fi
  dir="$repo"
  if [[ "$version" != current ]]; then dir="$tmp/$version"; fi
  mkdir -p "$tmp/bin/$version"
  for spec in "${specs[@]}"; do
    scenario="${spec%%:*}"
    (cd "$dir" && go test -c -o "$tmp/bin/$version/$scenario" "./examples/$scenario")
  done
  if [[ "$backend" == redis ]]; then
    (cd "$dir" && go test -c -o "$tmp/bin/$version/redis-load" ./plugins/storage/redis)
  fi
done
export STEPHARBOR_SCENARIO_LOAD=1
unset STEPHARBOR_SCENARIO_PROFILE
export STEPHARBOR_LOAD_TEST=1 GOMEMLIMIT=1GiB
failed=0
for round in 1 2; do
  order=("${modes[@]}")
  if [[ "$round" == 2 ]]; then
    order=()
    for ((i=${#modes[@]}-1;i>=0;i--)); do order+=("${modes[i]}"); done
  fi
  for mode in "${order[@]}"; do
    version=current
    case "$mode" in base|gorm) version="$mode";; esac
    export STEPHARBOR_PERSISTENCE_VARIANT="$mode"
    if [[ "$mode" == base ]]; then unset STEPHARBOR_PERSISTENCE_VARIANT; fi
    log="$out/$backend-$mode-$round.log"
    echo "===== AB backend=$backend variant=$mode round=$round =====" | tee "$log"
    for spec in "${specs[@]}"; do
      scenario="${spec%%:*}"; test_name="${spec#*:}"
      if ! "$tmp/bin/$version/$scenario" -test.v -test.count=1 -test.timeout=90s -test.run "^$test_name$/^$backend$" 2>&1 | tee -a "$log"; then failed=1; fi
    done
    if [[ "$backend" == redis ]]; then
      if ! "$tmp/bin/$version/redis-load" -test.v -test.count=1 -test.timeout=60s -test.run '^TestRedisWorkflowLoad$/^5000$' 2>&1 | tee -a "$log"; then failed=1; fi
    fi
  done
done
exit "$failed"
