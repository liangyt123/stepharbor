#!/usr/bin/env bash
# Run each real example/backend in a separate process, preserving raw and
# readable profiles. The baseline scenario-load step remains uninstrumented.
set -euo pipefail
export STEPHARBOR_SCENARIO_LOAD=1
export STEPHARBOR_SCENARIO_PROFILE=1
out="${1:-scenario-profiles}"
mkdir -p "$out"
out="$(cd "$out" && pwd)"
failed=0
for spec in 'activity-task:TestActivitySQLScenario' 'voice-room:TestVoiceRoomSQLScenario' 'postmatch:TestPostmatchSQLScenario' 'agent-harness:TestAgentHarnessScenario'; do
  scenario="${spec%%:*}"
  test_name="${spec#*:}"
  # Redis currently has only the agent scenario.
  if [[ "${STEPHARBOR_PROFILE_BACKEND:-}" == redis && "$scenario" != agent-harness ]]; then continue; fi
  dir="$out/$scenario"
  mkdir -p "$dir"
  binary="$dir/scenario.test"
  if ! go test -c -o "$binary" "./examples/$scenario"; then
    failed=1
    continue
  fi
  backends=(sqlite postgres mysql)
  if [[ "$scenario" == agent-harness ]]; then backends+=(redis); fi
  for backend in "${backends[@]}"; do
    if [[ -n "${STEPHARBOR_PROFILE_BACKEND:-}" && "$backend" != "$STEPHARBOR_PROFILE_BACKEND" ]]; then continue; fi
    target="$dir/$backend"
    mkdir -p "$target"
    echo "===== PROFILE $scenario/$backend ====="
    if ! "$binary" -test.v -test.count=1 -test.timeout=90s \
      -test.run "^$test_name$/^$backend$" \
      -test.cpuprofile="$target/cpu.pprof" \
      -test.memprofile="$target/heap.pprof" \
      -test.mutexprofile="$target/mutex.pprof" -test.mutexprofilefraction=1 \
      -test.blockprofile="$target/block.pprof" -test.blockprofilerate=1 \
      2>&1 | tee "$target/load.txt"; then
      failed=1
    fi
    for profile in cpu heap mutex block; do
      file="$target/$profile.pprof"
      [[ -s "$file" ]] || { failed=1; continue; }
      options=()
      if [[ "$profile" == heap ]]; then options=(-sample_index=alloc_space); fi
      if ! go tool pprof -top -nodecount=20 "${options[@]}" "$binary" "$file" > "$target/$profile-top.txt"; then failed=1; fi
      if ! go tool pprof -top -cum -nodecount=20 "${options[@]}" "$binary" "$file" > "$target/$profile-cumulative.txt"; then failed=1; fi
      echo "--- $scenario/$backend $profile ---"
      cat "$target/$profile-top.txt"
      echo "--- $scenario/$backend $profile cumulative ---"
      cat "$target/$profile-cumulative.txt"
    done
    if [[ -s "$target/heap.pprof" ]]; then
      if ! go tool pprof -top -nodecount=20 -sample_index=inuse_space "$binary" "$target/heap.pprof" > "$target/heap-inuse-top.txt"; then failed=1; fi
    fi
    grep -E 'SCENARIO_REPORT|PERSISTENCE_REPORT|SQL_PROFILE|SQL_HOTSPOT|SQL_SERVER_COUNTERS|SQL_WAIT_SAMPLES' "$target/load.txt" > "$target/metrics.txt" || true
  done
done
exit "$failed"
