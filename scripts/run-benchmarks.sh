#!/usr/bin/env bash
set -euo pipefail

repo="$(git rev-parse --show-toplevel)"
cd "$repo"

bench="${STEPHARBOR_BENCH_REGEX:-BenchmarkSingleTask}"
benchtime="${STEPHARBOR_BENCHTIME:-10000x}"
count="${STEPHARBOR_BENCH_COUNT:-5}"
stamp="$(date -u +%Y%m%dT%H%M%SZ)"
out="${STEPHARBOR_BENCH_OUTPUT:-$repo/benchmark-results/run-$stamp}"
mkdir -p "$out"

{
  printf 'timestamp_utc=%s\n' "$stamp"
  printf 'git_sha=%s\n' "$(git rev-parse HEAD)"
  printf 'git_branch=%s\n' "$(git branch --show-current)"
  printf 'go_version=%s\n' "$(go version)"
  printf 'goos_goarch=%s/%s\n' "$(go env GOOS)" "$(go env GOARCH)"
  printf 'gomaxprocs=%s\n' "${GOMAXPROCS:-runtime-default}"
  printf 'gogc=%s\n' "${GOGC:-runtime-default}"
  printf 'gomemlimit=%s\n' "${GOMEMLIMIT:-unset}"
  if [[ -n "${STEPHARBOR_POSTGRES_TEST_DSN:-}" ]]; then
    printf 'postgres=enabled\n'
  else
    printf 'postgres=disabled\n'
  fi
  printf 'benchmark_regex=%s\n' "$bench"
  printf 'benchtime=%s\n' "$benchtime"
  printf 'count=%s\n' "$count"
  uname -a
  if command -v lscpu >/dev/null 2>&1; then
    lscpu
  fi
} > "$out/environment.txt"

printf 'output=%s\n' "$out"
go test -run '^$' -bench "$bench" -benchmem \
  -benchtime="$benchtime" -count="$count" -timeout=15m \
  ./benchmarks/step 2>&1 | tee "$out/raw.txt"
