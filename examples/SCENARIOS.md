# Scenario validation

[简体中文](SCENARIOS.zh-CN.md)

[Examples](README.md) · [Performance](PERFORMANCE.md)

The synthetic Redis throughput benchmark is not a substitute for application
validation. These tests execute the actual example workflow and application SQL
against SQLite, PostgreSQL and MySQL (CI provides disposable test services).

| Scenario | Normal test | Load test | Correctness |
|---|---:|---:|---|
| Postmatch | 12 posts | 120 posts | HTTP submission, repeated idempotency key, moderation callbacks, rejected posts, SQL retrieval, composite memory key, final status and interaction count |
| Voice room | 12 sessions | 120 sessions | concurrent duplicate joins, concurrent leaves, exactly-once awards, seat and speaker release |
| Activity task | 30 jobs | 600 jobs | duplicate award requests, unmet goals, unique awards, result validation |

Run from the module root:

```sh
go test -v -count=1 ./examples/...
STEPHARBOR_SCENARIO_LOAD=1 go test -v -count=1 -run 'Test(VoiceRoom|Activity|Postmatch)SQLScenario' ./examples/...
```

Set STEPHARBOR_POSTGRES_TEST_DSN and STEPHARBOR_MYSQL_TEST_DSN to dedicated,
disposable test databases. **Do not use production databases:** fixtures drop
example tables before and after each scenario. SQLite uses temporary files.
The load test is a bounded concurrent burst, not a paced QPS benchmark.
SCENARIO_REPORT lines include measured throughput. CI also runs the tests
under the race detector at normal scale. Local provider calls simulate AI
services; no real LLM latency or external API rate limits are included.

## Per-scenario profiling

Run `bash scripts/profile-scenarios.sh` with the same dedicated databases.
Each of the 13 scenario/backend pairs runs in a separate test process and
produces CPU, heap, mutex and block profiles, flat and cumulative top reports,
heap in-use report and scenario/SQL metrics. The uninstrumented load step is
retained as the throughput baseline. SQL logger measures client-observed
statement time, not server execution time; pool waits are separate. SQL stats
include fixture setup and result validation. PostgreSQL server counters are
database-wide, MySQL counters server-wide, and PostgreSQL wait samples are
observations rather than exact lock durations. SQLite exposes pool wait stats
but no server lock counters. Agent approval timeouts and test polling are part
of profiles; distinguish those from framework costs. Profile overhead means
profiled throughput is not directly comparable with the uninstrumented baseline.

## CI layers

Every pull request and main push runs fast vet/unit checks, core integration
and race tests, and per-backend scenario jobs concurrently. The scenario jobs
run uninstrumented load first (reporting QPS in each job summary) and normal
size race checks afterwards. SQLite, PostgreSQL, MySQL and Redis scenario
jobs have isolated runners/services. Core jobs exclude the four named scenario
tests, which are covered by the matrix; core coverage excludes those scenarios.
The short Redis staircase load remains automatic. Superseded PR CI runs are
cancelled; the full repeated benchmarks and all 13 business CPU/heap/mutex/block
profiles are now in the manual Performance workflow. To collect full profiles,
run Actions > Performance > Run workflow and choose the target branch after
the workflow is available on the default branch. Local profiling still defaults
to all backends; STEPHARBOR_PROFILE_BACKEND selects one backend. Full and quick
load reports should be compared only with equivalent instrumentation and
runner settings. Parallel jobs reduce wall-clock latency, not total runner
minutes; actual duration depends on queue and available concurrency.

## Paired persistence A/B

Persistence A-B runs four backend jobs in parallel. Inside each job the
baseline commit 6f8e6a6 and current revision run on the same service/runner,
with fixed GOMAXPROCS=2, precompiled binaries, fresh fixtures, two repetitions
in reversed variant order, and no profiling. The SQL variants isolate direct
Advance, disabled shared effects, all direct commits, two dispatcher shards,
hybrid isolated Advance/adaptive delay, and the old GORM Exec call path
(the latter is patched only in a disposable worktree). Redis compares base,
current, direct, shards and hybrid plus 5000/s paced load. Full raw results,
per-round samples, median paired changes, batch fill and queue time are
available in the job artifacts. The baseline is the pre-grouping parallel CI
commit; A/B does not change production defaults. Two rounds are diagnostic,
not a statistical proof. No simultaneous variants compete on one runner.

### Short daily CI and manual A/B

CI retains vet, unit/integration, race, all 13 business scenarios and the Redis
100/5000 jobs/s endpoint checks. Intermediate Redis rates and full profiling
remain in Performance. Agent timeout coverage uses a real 250ms deadline on a
separate test plan after the unchanged 10s-window load and restart checks.
No production timeout is changed. Persistence A-B is manual only; quick
(default) compares base/current twice per backend, full runs all diagnostic
variants including explicitly forced batching. Run it from the Actions UI
once its workflow exists on the default branch. Each paired comparison keeps
variants sequential on the same runner; backend jobs remain parallel.

The application-facing performance selector is now `worker.Config.Performance`
(Auto, Latency or Throughput). The diagnostic variant helper still exercises
advanced batch settings internally; normal applications do not need to choose
them. No change to the manual A/B scope or ordinary CI triggers.

Auto now runs a conservative online persistence controller unless an explicit
profile or advanced tuning is set. Short CI scenarios may finish before its
128-completion/one-second observation windows mature; deterministic unit tests
exercise switching, cooldown, tail rejection, epoch isolation, failure and
probe expiry without sleeping. For a longer dedicated scenario run, the test
variant `STEPHARBOR_PERSISTENCE_VARIANT=auto` forces Auto even in the agent and
Redis benchmarks that intentionally specify a fixed throughput policy. The
short CI alone is not a claim of online convergence or universal optimality.

Auto batch capacity and delay now adapt inside the dispatcher. Deterministic
unit tests cover growth, shrinkage, cooldown, mixed groups, error handling and
hard limits; the dispatcher integration test checks that capacity changes do
not drop or duplicate queued submissions. Sustained performance comparison
remains manual; ordinary CI is unchanged.

### Sustained Auto validation (opt-in)

Persistence Sustained runs real Agent Harness workflows with immediate mock
approval and durable tool receipts: 6s low (1 client), 24s high (24 clients),
6s recovery (1 client). The worker remains alive across phases. Auto, Direct
and Throughput use identical concurrency (8), fixture and client counts,
executed twice in reversed order on each isolated backend runner. Each phase
drains and verifies results, and the test checks exactly two tool receipts per
completed job. Reports include completed jobs/s, end-to-end P50/P95/P99,
per-second actual dispatch route, and observed batch capacity bounds. These
are closed-loop workloads; throughput is not an external offered QPS. The
summary compares Auto to the best fixed mode in each paired round, with no
flaky performance pass/fail threshold. Ordinary CI skips this opt-in test.
Trigger manually after the workflow exists on main, or apply the
`performance-test` label to a PR to run the experiment explicitly.

The first sustained run exposed Redis cold-start overhead, repeated failed
probes and underfilled Batch probes. Auto now starts direct, backs off failed
probes and evaluates a stable full-capacity candidate before local tuning.
Redis fixture cleanup uses namespace-only batched UNLINK with a bounded
30-second timeout, rather than per-key round trips. Re-run the same paired
experiment to quantify any improvement.

## Additional computation patterns

| Example | Validated behavior | Backend |
|---|---|---|
| market-intelligence | Three evidence rounds, transmission, opposing evidence, deduplication, availability cutoff | SQLite, PostgreSQL, MySQL, Redis |
| auto-optimizer | Five measured workflow trials, two search rounds and correctness checks | SQLite |
| deep-research | Nested fan-out/fan-in, ordered lineage, one recursive worker | SQLite, PostgreSQL, MySQL, Redis |
| streaming-etl | Bounded admission, batched transformation, exact aggregate and backpressure | SQLite |
| multi-agent | Parallel review roles, feedback revision and consensus | SQLite, PostgreSQL, MySQL, Redis |
| model-training | Durable asynchronous waits, duplicate callbacks, weighted simulated memory, artifact verification | SQLite |
| automated-testing | Staged test matrices, selective infrastructure retry, durable execution evidence, fail-closed release gate | SQLite, PostgreSQL, MySQL, Redis |

Run `go test -v ./examples/...`. These are executable demonstration tests,
not production integrations; models, news, data and training are synthetic.
The optimizer measures actual local queue work but is not a statistical
performance study. No recursive cancellation, real GPU scheduler, live
market predictions or continuous production streaming is claimed.


## Verified snapshots

[CI 47532775133](https://github.com/liangyt123/stepharbor/actions/runs/47532775133), commit 5042933: 8/8 jobs passed, including the six new examples and four-backend scientific search. Automated testing was added later and is not included in this snapshot.

[CI run 47534958843](https://github.com/liangyt123/stepharbor/actions/runs/47534958843) (commit `e1f4b80`): all eight jobs passed. On SQLite, PostgreSQL, MySQL and Redis, the testing platform executed seven green-matrix attempts and four blocked-matrix attempts, with eleven unique remote execution records per backend. The basic automated-testing scenario also passed on all four backends.

## DAG integration

Run `go test -v ./... -run 'Test(IndependentDAG|DAGBindingAllBackends|DAGSubmitSQLAtomic)'` with the existing disposable database environment variables. Missing service addresses skip the applicable subtests. The shared contracts cover four backends, no-wave dependency release, append/seal, graph permits, failures, cancellation fencing and reopen. SQL admission tests cover rollback; Redis rejects SQL callbacks. The three migrated HTTP demos retain the earlier Search/Tree regression tests. DAG core four-backend validation: [CI 47646436953](https://github.com/liangyt123/stepharbor/actions/runs/47646436953). This is not a new throughput benchmark.
