# Reproducible performance benchmarks

[简体中文](README.zh-CN.md)

This suite is deliberately separate from production runtime code. It measures
public StepHarbor application paths and keeps benchmark-only database
dependencies out of the framework's production API.

## Status

The [PostgreSQL comparison](cross-framework/README.md) reports results for
sealed DAGs with LangGraph and single-task latency with River OSS. It includes
the workload boundaries, pinned drivers, and raw samples. Open-loop load
generation, hard process-kill recovery, and database-server profiling of the
exact benchmark workloads remain follow-up work.

## Current workloads

The Go benchmarks live in `step/benchmark_test.go`.

| Benchmark | Variants | What it measures | Important boundary |
|---|---|---|---|
| `BenchmarkSingleTask` | Memory and PostgreSQL; 1/4/8/12/24 workers; no-op/CPU/timer-I/O in Memory | Submit + execute + await for one task | Closed-loop producers; timer-I/O is not real network I/O |
| `BenchmarkWorkflow` | Memory and PostgreSQL; 3 sequential stages; 12 workers | End-to-end three-stage workflow | Includes all stage checkpoints and result retrieval |
| `BenchmarkSpawnJoin` | Memory, PostgreSQL and Redis; 128 `workflow.Compute` children; default and parallel resource limits | Spawn, execute, join and read ordered results via `FanOut` | One closed-loop producer and 12 workers. The parallel case uses 12 live, four database and four CPU permits. |
| `BenchmarkSpawnJoinScale` | Memory with 1 to 1,000 `workflow.Compute` children | FanOut latency and allocations across group sizes | Parallel resource limits with one producer, plus four concurrent producers at width 128 |
| `BenchmarkSearchRounds` | Memory, PostgreSQL and Redis; three rounds of 64 `workflow.Compute` children | Run `BindSearch` through durable joins and round checkpoints | One closed-loop producer, 12 workers, 12 live, four database and four CPU permits. |
| `BenchmarkBatch` | Memory and PostgreSQL; batch sizes 1/16/64/128; 12 workers | `SubmitBatch` followed by completion and result reads | Measures the complete batch lifecycle, not enqueue-only latency |
| `BenchmarkDAG` | Memory, PostgreSQL and Redis; chain/fan-out; 10/100/500 nodes; static and append/seal | End-to-end graph admission, scheduling and result materialization | `GraphHandle.Await` waits for commit notifications in Memory and polls run counters every 100 ms on PostgreSQL and Redis. API latency includes the final snapshot and result reads. |
| `BenchmarkDAGCompute` | Memory, PostgreSQL and Redis with `workflow.Compute`; chain/fan-out; 32/128/500 nodes | End-to-end execution of sealed graphs eligible for a graph lease | One producer, 12 workers and default resource limits |

Memory is a process-local native transactional store. It is useful for
measuring in-process scheduling and codec overhead, but it is **not a durable
backend** and must not be compared with River or LangGraph PostgreSQL results
as if the durability guarantees were equal.

The PostgreSQL benchmarks require a dedicated disposable database through
`STEPHARBOR_POSTGRES_TEST_DSN`. They use a 32-connection `database/sql` pool,
unique table prefixes, and remove their tables during cleanup. Do not point
them at a production database.

Latency is sampled on every operation in runs of up to 100 operations and on
every fourth operation in longer runs. P50/P95/P99 require at least 1,000
samples. Batch percentiles measure the completion of an entire batch.
`-benchmem` supplies allocations/op and bytes/op.

All current load tests are closed-loop: each producer waits for the submitted
operation to finish before submitting its next one. This is useful for
saturation and service-time comparisons, but it does not measure queue growth
under a fixed open-loop arrival rate. Do not present it as an open-loop
capacity test.

## Run the baselines

Pull requests run Memory smoke cases and focused correctness tests. Use local runs for development. GitHub Actions runs repeated measurements and profiles only through manual dispatch.

Run commands from the repository root.

```bash
# Memory single-task scaling; fixed 10,000 operations per sample.
go test -run '^$' -bench '^BenchmarkSingleTask$/memory' \
  -benchmem -benchtime=10000x -count=5 ./benchmarks/step

# PostgreSQL durable single-task scaling.
STEPHARBOR_POSTGRES_TEST_DSN='postgres://...' \
  go test -run '^$' -bench '^BenchmarkSingleTask$/postgres' \
  -benchmem -benchtime=10000x -count=5 ./benchmarks/step

# Three-stage workflow.
STEPHARBOR_POSTGRES_TEST_DSN='postgres://...' \
  go test -run '^$' -bench '^BenchmarkWorkflow$' \
  -benchmem -benchtime=5000x -count=5 ./benchmarks/step

# Batch lifecycle. Keep iterations modest because each iteration processes
# batch_size tasks and terminal results are retained until the app closes.
STEPHARBOR_POSTGRES_TEST_DSN='postgres://...' \
  go test -run '^$' -bench '^BenchmarkBatch$' \
  -benchmem -benchtime=20x -count=5 ./benchmarks/step

# DAG cases. One graph per sample is intentional for the 500-node cases.
STEPHARBOR_POSTGRES_TEST_DSN='postgres://...' \
  go test -run '^$' -bench '^BenchmarkDAG$' \
  -benchmem -benchtime=1x -count=5 ./benchmarks/step
```

Run the Redis lease workloads against a disposable standalone instance with
`STEPHARBOR_REDIS_TEST_ADDR` set. The [Redis lease results](results/redis-leases.md) and [Memory batching results](results/memory-batches.md) include paired comparisons and reproduction commands. The [Memory FanOut results](results/memory-join-leases.md) include the comparison across batch sizes and concurrent producers.

The helper scripts capture the exact revision and machine/runtime settings:

```bash
# Baseline output is written under ignored benchmark-results/.
STEPHARBOR_BENCH_REGEX='BenchmarkSingleTask/memory/workers=12/workload=noop' \
  STEPHARBOR_BENCHTIME=10000x STEPHARBOR_BENCH_COUNT=5 \
  bash scripts/run-benchmarks.sh

# One benchmark case, four independent profiling processes.
STEPHARBOR_BENCH_REGEX='BenchmarkSingleTask/memory/workers=12/workload=noop' \
  STEPHARBOR_PROFILE_BENCHTIME=10000x \
  bash scripts/profile-benchmarks.sh
```

For an initial smoke run, use `-benchtime=1x` for DAG and `-benchtime=10x`
for batch. Do not use the same iteration count for all workloads: a 128-item
batch and a 500-node graph are much more expensive than a single no-op task.

## Large DAG experiments

`benchmarks/dagscale` uses compressed sparse row (CSR) adjacency, integer
dependency counters and a topological ready queue. It runs with synthetic,
zero-work nodes at 10,000, 100,000 and 1,000,000 nodes.

```bash
GOMAXPROCS=4 go test -run '^$' -bench . -benchmem -benchtime=1x ./benchmarks/dagscale
GOMAXPROCS=4 go test -run '^$' -bench '^BenchmarkDAG$/^memory$' -benchmem \
  -benchtime=1x ./benchmarks/step
```

| Benchmark | Timed work |
| --- | --- |
| `BenchmarkGraphBuild` | Generate deterministic edges and build adjacency and counters. |
| `BenchmarkDependencyRelease` | Visit completed nodes in topological order and update their direct dependants. Restore counters outside the timer. |
| `BenchmarkReadyScheduling` | Initialize the working counters, dispatch and complete batches of up to 64 nodes, and release dependencies. Compare one FIFO with 16 FIFO queues served round-robin. A bitset skips empty queues. |

Chain, fan-out, fan-in, layered (two parents), denser layered (16 parents),
seeded sparse random, cross-partition and independent-run fixtures exercise
different edge and ready-set pressure. The independent-run case places whole
1,000-node chains on a queue. Scheduling reports edge and node counts,
cross-queue edges, the unit-work critical path, peak ready and in-flight
nodes, and simulated rounds.

The simulator uses one process and synchronous rounds with immediate
completion. The queue counts model placement. The timings exclude workers,
storage, data transport and failures. Node counts here apply to the simulator.
Use the StepHarbor Memory benchmark above for actual static and dynamic
Append/Seal execution within its existing graph limit.

The compact adjacency follows the CSR layout, and dependency release follows
the ready/done protocol of a topological scheduler. [SciPy CSR](https://docs.scipy.org/doc/scipy/reference/generated/scipy.sparse.csr_matrix.html) · [CPython graphlib](https://docs.python.org/3/library/graphlib.html)

## Memory DAG results from PR 59

The 500-node runs compare the PR base on `main` (`0f36e48`) with the tested PR
revision (`c84267d`). Both use the same `BenchmarkDAG` source, with 12 workers
and two closed-loop producers. The table shows the median of seven alternating
pairs, with 10 completed graphs per sample. Both binaries ran on the same
Linux/amd64 host (AMD EPYC 9V74), Go 1.25.0, four pinned logical CPUs,
`GOMAXPROCS=4`, `GOGC=100`, and `GOMEMLIMIT=5GiB`.

| 500-node workload | Graphs/s, main to PR | MiB allocated per graph, main to PR |
| --- | ---: | ---: |
| Static chain | 3.36 → 18.74 (5.57×) | 309.80 → 23.36 |
| Static fan-out and join | 3.74 → 19.52 (5.22×) | 281.50 → 24.00 |
| Dynamic chain, append and seal | 3.21 → 18.94 (5.89×) | 320.08 → 24.15 |

The figures cover graph admission, execution, waiting and result reads. The
base polls every 100 ms, and the PR uses commit notifications for Memory DAGs.
The measurements capture the cumulative effect on the public API path.
Allocated MiB per graph is the cumulative allocation volume from `-benchmem`.
There were too few samples per run for tail percentiles.

To reproduce one sample per revision from the repository root, use the same
Go version and repeat the final loop in alternating order. Adjust the CPU IDs
to match the host's available cores.

```bash
baseline=0f36e48adab7805a45315614ced1934b2725eb1b
candidate=c84267d3c969e73cf39f5752c685f1b821697c8a
study=$(mktemp -d)
mkdir -p "$study/main" "$study/candidate"
git archive "$baseline" | tar -x -C "$study/main"
git archive "$candidate" | tar -x -C "$study/candidate"
git archive "$candidate" benchmarks/step | tar -x -C "$study/main"
for revision in main candidate; do
  (cd "$study/$revision" && go test -c -o "$study/$revision.test" ./benchmarks/step)
done
for revision in main candidate; do
  GOMAXPROCS=4 GOGC=100 GOMEMLIMIT=5GiB taskset -c 0-3 "$study/$revision.test" \
    -test.run '^$' -test.bench '^BenchmarkDAG$/^memory$/^(static|dynamic)$/^(chain|fanout)$/^nodes=500$' \
    -test.benchmem -test.benchtime=10x -test.count=1
done
```

The separate adjacency-page experiment compares `fc73ffe` with `0c6c009`.
The 100,000-node tests ran the actual Memory DAG path with an experimental
size-limit override, eight workers, graph concurrency of 32, and completion
batches of eight with a 500 µs wait. Each topology had three alternating
pairs. The production limit is 1,000 nodes per graph.

| 100,000-node workload | Peak RSS, baseline to candidate | End-to-end, baseline to candidate |
| --- | ---: | ---: |
| Layered | 570.89 → 397.64 MiB | 8.007 → 7.442 s |
| Wide fan-out | 432.52 → 361.07 MiB | 6.483 → 6.240 s |
| High fan-in | 444.15 → 373.91 MiB | 6.844 → 6.818 s |

At 1,000 nodes, 21 pairs per topology showed little time difference. In the
wide fan-out case the median paired time ratio was 2.5% slower. The
100,000-node table measures the adjacency-page change at experimental scale.
The [sample data](results/pr-59.tsv) includes both comparisons and the stress
screening runs. GitHub's [benchmark smoke run](https://github.com/liangyt123/stepharbor/actions/runs/48477255458)
verified correctness on `c84267d` with one iteration per case.

## Profile protocol

`scripts/profile-benchmarks.sh` builds the benchmark test binary once and
collects each profile in a fresh process:

- CPU: `-test.cpuprofile`
- Heap: `-test.memprofile`, inspected as both `alloc_space` and `inuse_space`
- Mutex: `-test.mutexprofile` with fraction 1
- Block: `-test.blockprofile` with rate 1

The high mutex/block sampling rates intentionally increase instrumentation
overhead. Those runs are for diagnosis only; never use their throughput as
the uninstrumented benchmark result. Compare profile tops and cumulative
stacks, then re-run the ordinary benchmark with no profiles.

Useful manual commands:

```bash
go tool pprof -top benchmark-results/profile-*/stepbench.test \
  benchmark-results/profile-*/cpu.pprof

go tool pprof -top -sample_index=alloc_space \
  benchmark-results/profile-*/stepbench.test \
  benchmark-results/profile-*/heap.pprof

go tool pprof -top -sample_index=inuse_space \
  benchmark-results/profile-*/stepbench.test \
  benchmark-results/profile-*/heap.pprof
```

For database-side query and lock evidence, retain the existing
`scripts/profile-scenarios.sh` workflow and its `SQL_PROFILE`,
`SQL_HOTSPOT`, `SQL_SERVER_COUNTERS`, and `SQL_WAIT_SAMPLES` output. That
scenario profiler is not yet wired into these new microbenchmarks; database
query/lock metrics for the exact benchmark cases remain an explicit gap.

## Fair cross-framework comparison rules

Use these rules for comparisons of equivalent guarantees. The published
PostgreSQL results report end-to-end outcomes and identify the checkpoint and
completion boundaries for each implementation:

1. Compare durable workloads only on the same PostgreSQL major version,
   database instance, schema isolation, connection limits, payload shape,
   worker count, and durability boundary.
2. Keep StepHarbor Memory results in a separate, clearly labelled category.
3. River OSS is a background-job queue. A River OSS multi-stage chain must be
   labelled as application-level composition, not a native River workflow.
   River Pro workflows/sequences are a separate product and must not be
   represented as OSS results.
4. Pin River to a release compatible with the repository's Go 1.25 baseline.
   River v0.44.1 declares `go 1.25.0`; newer River releases must not silently
   change the toolchain in this comparison.
5. LangGraph must use a PostgreSQL checkpointer and an explicitly selected
   durability mode. Its checkpoints are written at graph super-step
   boundaries; match the number and semantics of state commits, not just the
   number of Python nodes.
6. Report Go/Python runtime and driver overhead separately. A Go-vs-Python
   result is an end-to-end stack comparison, not proof that one graph
   algorithm is intrinsically faster.
7. Publish raw output, environment metadata, repeated samples, variance,
   failures, and exact commands. Never omit a failed run from the report.

Reference documentation:
- [River transactional enqueueing and batch insertion](https://riverqueue.com/docs)
- [River repository and OSS feature set](https://github.com/riverqueue/river)
- [LangGraph persistence](https://docs.langchain.com/oss/python/langgraph/persistence)
- [LangGraph checkpoint boundaries and durability modes](https://docs.langchain.com/oss/python/langgraph/checkpointing)

## Recovery validation

The repository already has focused correctness coverage, including
`TestCallbackSurvivesApplicationRestart`,
`TestLostLeaseDiscardsHandlerOutcome`, and
`TestPersistenceFailureDoesNotInventSuccessOrRetry`. Run the full repository
tests and race suite before accepting an optimization:

```bash
go test ./...
go test -race ./...
```

These tests are not a substitute for the planned child-process kill/restart
matrix. The benchmark suite does not yet claim exactly-once external effects:
queue execution is at-least-once and external side effects still require
idempotency or reconciliation.

## Optimization acceptance

For each proposed optimization, retain:

- baseline and candidate commit SHAs;
- same machine, Go version, `GOMAXPROCS`, database version and pool settings;
- at least five uninstrumented samples for throughput and latency;
- CPU, heap, mutex and block profile evidence from separate runs;
- database query/lock evidence where applicable;
- `go test ./...`, `go test -race ./...`, and relevant restart/fault tests;
- a note for any regression, unsupported backend or unrun comparison.

No production code should be changed solely because a profile looks suspicious.
First reproduce the hotspot, change one variable, and re-run the same workload.
