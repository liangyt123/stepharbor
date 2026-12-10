#!/usr/bin/env bash
set -euo pipefail

bench=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
root=$(cd -- "$bench/../.." && pwd)
out=${1:?provide a directory for the benchmark samples}
cpus=${BENCH_CPUSET:-0-3}
rounds=${BENCH_ROUNDS:-7}
python=${BENCH_PYTHON:-python3.12}
: "${STEPBENCH_DSN:?set the DSN of a dedicated disposable PostgreSQL instance}"
mkdir -p "$out"
out=$(cd -- "$out" && pwd)
build=$(mktemp -d)
trap 'rm -rf -- "$build"' EXIT

export GOWORK=off GOTOOLCHAIN=local GOMAXPROCS=4 GOGC=100
export LANGSMITH_TRACING=false LANGCHAIN_TRACING_V2=false
{
  git -C "$root" rev-parse HEAD
  go version
  "$python" --version
  printf 'CPU affinity: %s\n' "$cpus"
} > "$out/environment.txt"
(cd "$root" && go build -o "$build/step" ./benchmarks/cross-framework/step-dag &&
  go build -o "$build/step-task" ./benchmarks/cross-framework/step-task)
(cd "$bench/river" && go build -buildvcs=false -o "$build/river" .)

for ((trial = 1; trial <= rounds; trial++)); do
  variants=(step lang step_parallel)
  offset=$(((trial - 1) % 3))
  for shape in chain fanout; do
    nodes=32
    if [[ "$shape" == fanout ]]; then nodes=128; fi
    for j in {0..2}; do
      variant=${variants[(offset + j) % 3]}
      name="$out/$shape-$variant-$trial"
      if [[ "$variant" == lang ]]; then
        timeout 90s taskset -c "$cpus" "$python" "$bench/langgraph_driver.py" \
          --shape "$shape" --nodes "$nodes" --trials=5 > "$name.json" 2> "$name.stderr"
      else
        parallel=()
        if [[ "$variant" == step_parallel ]]; then parallel=(--parallel); fi
        taskset -c "$cpus" "$build/step" --shape "$shape" --nodes "$nodes" --trials=5 \
          "${parallel[@]}" > "$name.json" 2> "$name.stderr"
      fi
    done
  done
done

for ((trial = 1; trial <= rounds; trial++)); do
  variants=(step river)
  if ((trial % 2 == 0)); then variants=(river step); fi
  for variant in "${variants[@]}"; do
    binary="$build/step-task"
    if [[ "$variant" == river ]]; then binary="$build/river"; fi
    name="$out/task-$variant-$trial"
    taskset -c "$cpus" "$binary" --trials=30 > "$name.json" 2> "$name.stderr"
  done
done
