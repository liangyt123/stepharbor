#!/usr/bin/env bash
set -euo pipefail

repo="$(git rev-parse --show-toplevel)"
cd "$repo"

bench="${STEPHARBOR_BENCH_REGEX:-'^BenchmarkSingleTask$/memory/workers=12/workload=noop$'}"
benchtime="${STEPHARBOR_PROFILE_BENCHTIME:-10000x}"
stamp="$(date -u +%Y%m%dT%H%M%SZ)"
if [[ -n "${STEPHARBOR_PROFILE_OUTPUT:-}" ]]; then
  out="$STEPHARBOR_PROFILE_OUTPUT"
  mkdir -p "$out"
else
  mkdir -p "$repo/benchmark-results"
  out="$(mktemp -d "$repo/benchmark-results/profile-$stamp-XXXXXX")"
fi

binary="$out/stepbench.test"
go test -c -o "$binary" ./benchmarks/step

{
  printf 'timestamp_utc=%s\n' "$stamp"
  printf 'git_sha=%s\n' "$(git rev-parse HEAD)"
  printf 'git_branch=%s\n' "$(git branch --show-current)"
  printf 'git_status=%s\n' "$(git status --short | tr '\n' ' ')"
  printf 'go_version=%s\n' "$(go version)"
  printf 'goos_goarch=%s/%s\n' "$(go env GOOS)" "$(go env GOARCH)"
  printf 'gomaxprocs_env=%s\n' "${GOMAXPROCS:-unset (Go runtime default)}"
  printf 'gogc=%s\n' "${GOGC:-runtime-default}"
  printf 'gomemlimit=%s\n' "${GOMEMLIMIT:-unset}"
  printf 'nproc=%s\n' "$(nproc 2>/dev/null || echo unavailable)"
  if command -v lscpu >/dev/null 2>&1; then lscpu; fi
  if command -v free >/dev/null 2>&1; then free -h; fi
  for limit_file in /sys/fs/cgroup/cpu.max /sys/fs/cgroup/memory.max; do
    if [[ -r "$limit_file" ]]; then printf '%s=%s\n' "$limit_file" "$(cat "$limit_file")"; fi
  done
  if [[ -n "${STEPHARBOR_POSTGRES_TEST_DSN:-}" ]]; then
    printf 'postgres=enabled\n'
    if command -v psql >/dev/null 2>&1; then
      if pg_settings="$(PGCONNECT_TIMEOUT=5 psql "$STEPHARBOR_POSTGRES_TEST_DSN" -XAt -F '|' -c "SELECT current_setting('server_version'), current_setting('max_connections'), current_setting('shared_buffers'), current_setting('synchronous_commit'), current_setting('fsync'), current_setting('full_page_writes')" 2>&1)"; then
        printf 'postgres_server_settings=%s\n' "$pg_settings"
      else
        printf 'postgres_server_settings_unavailable=%s\n' "${pg_settings//$'\n'/ }"
      fi
    else
      printf 'postgres_server_settings=not-collected (psql unavailable)\n'
    fi
  else
    printf 'postgres=disabled\n'
  fi
  printf 'benchmark_regex=%s\n' "$bench"
  printf 'benchtime=%s\n' "$benchtime"
  uname -a
} > "$out/environment.txt"

run_profile() {
  local name="$1"
  shift
  echo "===== PROFILE $name ====="
  "$binary" -test.run '^$' -test.bench "$bench" \
    -test.benchtime "$benchtime" -test.count=1 -test.timeout=15m \
    "$@" 2>&1 | tee "$out/$name.log"
}

run_profile cpu "-test.cpuprofile=$out/cpu.pprof"
run_profile heap "-test.memprofile=$out/heap.pprof"
run_profile mutex "-test.mutexprofile=$out/mutex.pprof" "-test.mutexprofilefraction=1"
run_profile block "-test.blockprofile=$out/block.pprof" "-test.blockprofilerate=1"

go tool pprof -top -nodecount=25 "$binary" "$out/cpu.pprof" > "$out/cpu-top.txt"
go tool pprof -top -nodecount=25 -sample_index=alloc_space \
  "$binary" "$out/heap.pprof" > "$out/heap-alloc-top.txt"
go tool pprof -top -nodecount=25 -sample_index=inuse_space \
  "$binary" "$out/heap.pprof" > "$out/heap-inuse-top.txt"
go tool pprof -top -nodecount=25 "$binary" "$out/mutex.pprof" > "$out/mutex-top.txt"
go tool pprof -top -nodecount=25 "$binary" "$out/block.pprof" > "$out/block-top.txt"

printf 'profiles=%s\n' "$out"
