# PostgreSQL benchmarks with LangGraph and River OSS

[简体中文](README.zh-CN.md)

StepHarbor's sealed compute graphs finished sooner than LangGraph on both tested
topologies. This comparison measures the time from submission through reading
the persisted result.

| Workload | StepHarbor default limits | StepHarbor parallel limits | LangGraph |
| --- | ---: | ---: | ---: |
| 32-node chain | 12.29 ms | 12.74 ms | 69.35 ms |
| 128-node fan-out and join | 37.43 ms | 36.37 ms | 118.97 ms |

The table reports the median of seven round medians. At default limits,
LangGraph took 5.71× as long on the chain and 3.23× as long on the fan-out,
using the median of the paired ratios. StepHarbor finished sooner in all
seven rounds for both shapes, at either resource setting.

## Single-task result latency

| Workload | StepHarbor | River OSS |
| --- | ---: | ---: |
| One producer, one outstanding task | 2.96 ms | 249.90 ms |

Each job increments an integer. The producer waits for completion, reads the
persisted result, verifies it, and then submits the next job. The timing ends
after the result read. River's default completion batch cadence accounts for
the roughly 250 ms wait at this load. Saturated throughput requires a separate
load test. [River completion code](https://github.com/riverqueue/river/blob/v0.44.1/internal/jobcompleter/job_completer.go#L369-L401)

## Workload and environment

- Measured StepHarbor at [`51a3a2d`](https://github.com/liangyt123/stepharbor/commit/51a3a2d197d60fd0ee3fbe3245de7b3d6d72b65f), with Go 1.25.0. LangGraph was 1.3.1 with `langgraph-checkpoint-postgres` 3.2.1 on Python 3.12.14. River OSS was v0.44.1 on Go 1.25.0.
- The clients ran on four pinned logical CPUs of the same Linux amd64 host, an AMD EPYC 9V74. The Go clients used `GOMAXPROCS=4` and `GOGC=100`. Every framework used the same PostgreSQL 16.16 instance, isolated schemas, and a 32-connection pool limit. [PostgreSQL settings and image digest](../results/cross-framework-postgres-settings.txt)
- Both DAG drivers computed the same integer results and checked every node. StepHarbor used a sealed `workflow.Compute` graph, eligible to run under one graph lease with batched checkpoints. LangGraph used `PostgresSaver` with `durability="sync"` and read the terminal state via `get_state`. Its super-step checkpoints and pending writes preserve state at different boundaries from StepHarbor's graph lease.
- StepHarbor configured 12 workers and a per-graph parallelism limit of 12. Its default global limits were 2 live, 1 database, and 1 CPU permit; parallel limits were 12 live, 12 database, and 4 CPU permits. LangGraph's concurrency limit was 12. River used its default fetch and completion settings and a queue limit of 12 workers.
- DAG rounds rotated the three configurations, warmed one graph, and timed five. Single-task rounds alternated the two frameworks, warmed eight jobs, and timed 30. Database setup, startup, and output assertions were outside the timed interval. All 56 rounds completed, yielding 630 timed samples. The samples include round and run order for checking variability. [Raw CSV](../results/cross-framework-postgres.csv)

## Reproduce

Install Go 1.25.0, Python 3.12, Bash, and Linux `taskset`. Run the following
from a checkout of the measured commit with these benchmark drivers available.
Use a disposable PostgreSQL instance. Each run creates isolated schemas in
the supplied database, so discard the instance after testing.

```bash
bench=/path/to/step-harbor/benchmarks/cross-framework
python3.12 -m venv /tmp/stepharbor-cross-framework-venv
/tmp/stepharbor-cross-framework-venv/bin/python -m pip install -r "$bench/requirements.txt"

export STEPBENCH_DSN='postgres://user:password@127.0.0.1:5432/benchdb?sslmode=disable'
export BENCH_PYTHON=/tmp/stepharbor-cross-framework-venv/bin/python
bash "$bench/run.sh" /tmp/stepharbor-cross-framework-samples
"$BENCH_PYTHON" "$bench/summarize.py" /tmp/stepharbor-cross-framework-samples /tmp/stepharbor-cross-framework.csv
```

The runner builds StepHarbor from the checkout that contains it. To reproduce
the published numbers, place the driver directory under `benchmarks/` in a
`51a3a2d` checkout. Set `BENCH_CPUSET` if CPUs 0–3 are unavailable. For a
one-round smoke run set `BENCH_ROUNDS=1` and pass `--rounds 1` to the summarizer.
The output directory records each round's JSON, stderr, and toolchain
metadata.
