#!/usr/bin/env bash
set -euo pipefail

repo="$(git rev-parse --show-toplevel)"
cd "$repo"

bench="${STEPHARBOR_BENCH_REGEX:-'^BenchmarkSingleTask$/memory/workers=12/workload=noop$'}"
benchtime="${STEPHARBOR_PROFILE_BENCHTIME:-10000x}"
stamp="$(date -u +%Y%m%dT%H%M%SZ)"
out="${STEPHARBOR_PROFILE_OUTPUT:-$repo/benchmark-results/profile-$stamp}"
mkdir -p "$out"

binary="$out/stepbench.test"
go test -c -o "$binary" ./benchmarks/step

{
  printf 'timestamp_utc=%s\n' "$stamp"
  printf 'git_sha=%s\n' "$(git rev-parse HEAD)"
  printf 'git_branch=%s\n' "$(git branch --show-current)"
  printf 'go_version=%s\n' "$(go version)"
  printf 'goos_goarch=%s/%s\n' "$(go env GOOS)" "$(go env GOARCH)"
  printf 'gomaxprocs=%s\n' "${GOMAXPROCS:-runtime-default}"
  printf 'benchmark_regex=%s\n' "$bench"
  printf 'benchtime=%s\n' "$benchtime"
  if [[ -n "${STEPHARBOR_POSTGRES_TEST_DSN:-}" ]]; then
    printf 'postgres=enabled\n'
  else
    printf 'postgres=disabled\n'
  fi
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
