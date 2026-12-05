#!/usr/bin/env bash
# Independent backends in parallel, all policies sequential on each runner.
set -euo pipefail
backend="${1:?backend required}"
case "$backend" in sqlite|postgres|mysql|redis) ;; *) exit 2;; esac
mkdir -p sustained-results
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
go version > sustained-results/environment.txt
git rev-parse HEAD >> sustained-results/environment.txt
lscpu >> sustained-results/environment.txt
go test -c -o "$tmp/agent" ./examples/agent-harness
export STEPHARBOR_SUSTAINED_TEST=1 GOMEMLIMIT=1GiB
unset STEPHARBOR_SCENARIO_PROFILE
failed=0
for round in 1 2; do
  modes=(auto direct batch)
  if [[ "$round" == 2 ]]; then modes=(batch direct auto); fi
  for mode in "${modes[@]}"; do
    log="sustained-results/$backend-$mode-$round.log"
    echo "===== SUSTAINED backend=$backend variant=$mode round=$round =====" | tee "$log"
    if ! STEPHARBOR_PERSISTENCE_VARIANT="$mode" "$tmp/agent" -test.v -test.count=1 -test.timeout=110s -test.run "^TestAgentHarnessSustained$/^$backend$" 2>&1 | tee -a "$log"; then failed=1; fi
  done
done
exit "$failed"
