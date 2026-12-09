#!/usr/bin/env bash
set -euo pipefail

repo="$(git rev-parse --show-toplevel)"
cd "$repo"

bench="${STEPHARBOR_BENCH_REGEX:-BenchmarkSingleTask}"
benchtime="${STEPHARBOR_BENCHTIME:-10000x}"
count="${STEPHARBOR_BENCH_COUNT:-5}"
stamp="$(date -u +%Y%m%dT%H%M%SZ)"
if [[ -n "${STEPHARBOR_BENCH_OUTPUT:-}" ]]; then
  out="$STEPHARBOR_BENCH_OUTPUT"
  mkdir -p "$out"
else
  mkdir -p "$repo/benchmark-results"
  out="$(mktemp -d "$repo/benchmark-results/run-$stamp-XXXXXX")"
fi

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
  printf 'count=%s\n' "$count"
  uname -a
} > "$out/environment.txt"

printf 'output=%s\n' "$out"
go test -run '^$' -bench "$bench" -benchmem \
  -benchtime="$benchtime" -count="$count" -timeout=15m \
  ./benchmarks/step 2>&1 | tee "$out/raw.txt"
