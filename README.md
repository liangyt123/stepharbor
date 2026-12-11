# StepHarbor

[![License: Apache-2.0](https://img.shields.io/badge/License-Apache--2.0-blue.svg)](LICENSE)

[简体中文](README.zh-CN.md)

**Typed workflow and computation orchestration for Go, with optional durability.**

Run static graphs, asynchronous callbacks, dynamic dependency graphs (DAGs), fan-out, iterative search, and parallel joins on one runtime. Define typed state and domain policies; StepHarbor handles scheduling, persistence, leases, recovery, and resource admission.

[Architecture](ARCHITECTURE.md) · [Guide](GUIDE.md) · [Extensions](docs/EXTENSIONS.md) · [Examples](examples/README.md) · [Validation](examples/SCENARIOS.md) · [Performance](examples/PERFORMANCE.md) · [Benchmark suite](benchmarks/README.md)

## AI integration

Use the [Agent Skill](.agents/skills/stepharbor/SKILL.md) to build with StepHarbor, or connect a running local service via CLI and MCP. Registered typed capabilities share the same durable runtime; the bundled service provides a task and DAG demonstration. See [setup, tools and optional Ollama evaluation](docs/AI-INTEGRATION.md).

## Core capabilities

- **Typed workflows:** generic Go state, declared branches, durable checkpoints, and asynchronous waits.
- **Dynamic execution:** spawn/join, early decisions, direct cancellation, and bounded iterative search.
- **Durable DAG:** multi-parent dependencies, runtime append, ordered parent results, event-driven admission and graph-level cancellation on SQL and standalone Redis.
- **Shared runtime:** one worker model across SQL and standalone Redis, with Auto, Latency, and Throughput persistence profiles.
- **Composable computation:** retrieval, ranking, batching, caching, resource admission, and cumulative budgets.
- **External execution:** stable execution identities, immutable artifact references, and explicit reconciliation boundaries.

## Architecture

The architecture diagram is generated from the active Go source for the selected build; it is not a hand-maintained picture. Run the source audit from the repository root:

```sh
go run ./tools/architecture-audit -root . -output ./stepharbor-reports/architecture
go run ./tools/architecture-audit -root . -focus examples/math-discovery -output ./stepharbor-reports/math-discovery
```

The first command creates a compact layer overview. The focused command also creates a bounded source call-flow map for Math Discovery. Each report includes JSON evidence and Markdown; Mermaid files are written separately as `.overview.mmd` and, for focused runs, `.callflow.mmd`. Self-CI regenerates these views and checks that repeated reports are byte-for-byte deterministic.

The overview is derived from active Go package imports. The focused call-flow groups statically resolved cross-file calls from Go type information. It is a navigation aid, not a business DAG, a runtime trace, or proof that every branch executes. Runtime-generated topology that depends on model output or business data cannot be known from source alone; inspect the planner, its schema, admission validation, budgets, and termination rules separately.

See the [architecture guide](ARCHITECTURE.md) for component responsibilities and execution contracts, and the [architecture audit guide](tools/architecture-audit/README.md) for analysis details.

## Quickstart

For a new independent Go project, start with the [consumer guide](docs/CONSUMER.md). API fragments use `preset` (`github.com/liangyt123/stepharbor/plugins/storage/preset`) and, for workflow codecs, `recordcodec` (`github.com/liangyt123/stepharbor/plugins/codec/record`).

Requires Go 1.25 or later. Clone the repository and run commands from the module root. SQLite examples require CGO and a C compiler.

```sh
git clone https://github.com/liangyt123/stepharbor.git
cd stepharbor
go run ./examples/quickstart
```

### Durable task

```sh
go run ./examples/quickstart/task
```

Execute a typed durable task with a scoped runtime. Error checks are omitted below; the [complete runnable program](examples/quickstart/task/main.go) includes them.

```go
result, err := stepharbor.RunTask(ctx, preset.SQLite("app.db"), "double", "1", "job-001", 21,
    func(ctx context.Context, n int) (int, error) {
        return n * 2, nil
    }) // 42
```

See the [application API guide](docs/APPLICATION.md). The application facade reuses Engine, Workflow and Search; use lower-level APIs for custom integrations.

## Execution modes

Choose how to execute the same typed plan, rather than defining a second workflow.

| Mode | Entry | Semantics |
|---|---|---|
| Direct | `plan.Run(ctx, input, workflow.WithMaxSteps(1024))` | Synchronous typed steps and declared branches, no queue, serialization or store. |
| Memory | `preset.Memory()` | Process-local queued orchestration: Task, Workflow, DAG, Search, Tree, FanOut, retries and callbacks. |
| Durable | `preset.SQLite(path)`, `preset.SQL(...)`, `preset.Redis(...)` | Queued orchestration with persistent checkpoints and recovery when storage is configured durably. |

```go
// Direct: no application or storage setup.
result, err := plan.Run(ctx, input)

// Memory: keep the same Bind / Start / Submit / Await / Close lifecycle.
app, err := stepharbor.Open(ctx, preset.Memory(preset.WithWorkers(4)))
```

Direct execution runs in the caller's goroutine, with a default limit of 1024 handler invocations. It reuses declared edge validation. Async steps are rejected before any handler runs; waits, spawn and transactional effects returned by a handler fail explicitly. The caller owns concurrency, retry policy, cancellation and external effects; existing Operation and scheduler policies can be composed explicitly. No automatic Worker middleware or recovery is provided in Direct mode.

Memory uses an owned, private native transactional store per Open. It needs no database service or persistent application-state file and does not execute SQL. Data and callbacks are lost on Close or process exit; there is no cross-process recovery. Bound workload and retained results to control memory usage. Use Durable for restart recovery or persistent SQL business transactions. External effects are not rolled back by closing a Memory application.

## Choose a business API

| Need | Entry point | Example |
|---|---|---|
| One durable task | RunTask | [Task quickstart](examples/quickstart/task/main.go) |
| Sequential or branching workflow | Flow + RunFlow | [Pipeline](examples/quickstart/pipeline/main.go) · [Branches](examples/quickstart/main.go) |
| Iterative search and decisions | RunSearch | [Auto optimizer](examples/auto-optimizer/README.md) |
| Recursive spawn and join | RunTree | [Recursive research scenarios](examples/deep-research/README.md) |
| Dynamic dependencies, multiple parents | BindDAG | [Deep research DAG](examples/deep-research/README.md) |
| One-round parallel dispatch | FanOut | [Group chat](examples/group-chat/README.md) |
| Long-running services, multiple plans and callbacks | Open / Bind / Start / Close | [Payment](examples/payment/README.md) |

Use `Transform` for simple stages, `Do` for explicit outcomes and transactional effects, `Await` for callbacks, and `Stage.To` for branches. All durable entry points reuse the same Plan, Worker and storage contracts. Recommendation and matching can also run without a durable runtime.

## Durable dependency graphs

BindDAG reuses typed workflow plans, workers and canonical results. Each node is admitted when its dependencies succeed and a graph permit is free; unrelated running nodes do not create a wave barrier. Use Create / Append / Seal for dynamic topology, or Run for a sealed graph. See the [DAG contract](src/dag/README.md) and [application guide](docs/APPLICATION.md#dynamic-dependency-graphs).

## Examples

| Example | Pattern | Entry point |
|---|---|---|
| [Quickstart](examples/quickstart/README.md) | Typed branches | `go run ./examples/quickstart` |
| [Room recommendation](examples/room-recommendation/README.md) | Recall and rerank | `go run ./examples/room-recommendation` |
| [Voice matching](examples/voice-matching/README.md) | Mutual matching | `go run ./examples/voice-matching` |
| [Activity task](examples/activity-task/README.md) | Transactional awards | `go run ./examples/activity-task` |
| [Agent harness](examples/agent-harness/README.md) | Tool loop and approval | `go run ./examples/agent-harness serve` |
| [Durable review](examples/durable-review/README.md) | Callbacks and restart | `go run ./examples/durable-review serve` |
| [Postmatch](examples/postmatch/README.md) | Content pipeline | `POSTMATCH_DEMO=1 go run ./examples/postmatch` |
| [Voice room](examples/voice-room/README.md) | Reservation and lifecycle | `go run ./examples/voice-room` |
| [Scientific discovery](examples/scientific-discovery/README.md) | Adaptive Search + evidence DAG | `go run ./examples/scientific-discovery` |
| [Mathematical research](examples/math-discovery/README.md) | User-topic DAG + bounded arithmetic checks | `python3 examples/math-discovery/scripts/deploy.py explore math-001 --topic "Fermat"` |
| [Market intelligence](examples/market-intelligence/README.md) | Point-in-time evidence | `go run ./examples/market-intelligence` |
| [Auto optimizer](examples/auto-optimizer/README.md) | Measured configuration search | `go run ./examples/auto-optimizer` |
| [Deep research](examples/deep-research/README.md) | Shared evidence DAG; recursive tree scenarios | `go run ./examples/deep-research` |
| [Streaming ETL](examples/streaming-etl/README.md) | Batching and backpressure | `go run ./examples/streaming-etl` |
| [Multi-agent](examples/multi-agent/README.md) | Review and revision | `go run ./examples/multi-agent` |
| [Model training](examples/model-training/README.md) | Async resource admission | `go run ./examples/model-training` |
| [Automated testing](examples/automated-testing/README.md) | DAG test matrix and release gates | `go run ./examples/automated-testing` |
| [Self-CI](examples/self-ci/README.md) | Real engineering check orchestration | `go run ./examples/self-ci` |
| [Payment workflow](examples/payment/README.md) | Async settlement, reconciliation and refunds | `go run ./examples/payment` |
| [Group chat](examples/group-chat/README.md) | Sharded fan-out and offline history | `go run ./examples/group-chat` |

## Validation

```sh
go test ./...
go test -race ./...
```

The [validation guide](examples/SCENARIOS.md) describes disposable databases, scenario matrices, and performance experiments. News, agent, and training fixtures are synthetic; measurements are not production SLAs. Arbitrary transactional application effects require SQL. Fencing does not guarantee exactly-once external effects.

## License

This project is licensed under the [Apache License 2.0](LICENSE). See [NOTICE](NOTICE) for project attribution. Third-party components remain subject to their respective licenses.

Optional cache capabilities live in [plugins/cache](plugins/cache/README.md). Core execution does not depend on plugins.

### Graceful service shutdown

Use `app.Shutdown(shutdownCtx)` while the context passed to `Start` is still alive. It rejects new handle calls, stops new claims and lets already claimed execution windows persist with leases and managed components alive. Unclaimed jobs and durable waits remain in storage. Deadline expiry falls back to `Close`; cancellation-cooperative handlers are required. `Close` retains immediate-stop semantics, and crashed or unacknowledged leases recover through expiry and fencing. This is not a promise to finish an entire workflow tree before shutdown.

Unstarted acknowledged leases may be returned through the optional `queue.LeaseReleaser` contract. Built-in SQL and Redis adapters preserve checkpoints and invalidate the old fence; an unsupported adapter or failed release falls back to expiry. An interrupted handler or ambiguous persistence is never released through this path.

### Default application shutdown

`Start(ctx)` cancellation and `Close()` now request graceful draining by default (`Config.ShutdownTimeout`, 30 seconds by default). `Shutdown(ctx)` supplies an explicit deadline; `Abort()` immediately cancels execution. Durable waits and unclaimed jobs remain persisted. Managed dependencies stay alive while workflow workers drain; independent external services still require appropriate lifecycle registration. Uncooperative handlers can delay final cleanup.

## Contributor formatting hook

After cloning, run `bash scripts/install-hooks.sh`. The versioned pre-commit hook checks staged Go contents with the Go toolchain's `gofmt`, including partial staging, and rejects invalid/unformatted files without changing your working tree or index. Format and restage intended changes before committing. Existing custom hooks are preserved; integrate manually if installation refuses. `bash scripts/test-hooks.sh` tests the hook in a disposable repository. Remote API commits bypass local Git hooks; contributors must run the actual formatter before publishing changes, and CI must pass before merge.

For staged `.github/workflows/*.yml` and `*.yaml` changes, the same hook runs actionlint against the index, not the working tree. Install it once with `go install github.com/rhysd/actionlint/cmd/actionlint@v1.7.7` and add the Go binary directory to PATH. Missing actionlint rejects workflow commits only. Before remote API publication, validate the exact proposed workflow with actionlint; local hooks cannot intercept API writes.

### Agent instruction loading

Start with [AGENTS.md](AGENTS.md) and the [StepHarbor Skill](.agents/skills/stepharbor/SKILL.md). Use native agent instruction and Skill discovery where supported, or read the files explicitly at the target ref. Load relevant references and capability guides on demand. The repository does not install an AI context injection hook. Git pre-commit and required CI checks remain separate enforcement mechanisms.

For independent teams and applications, see [multi-repository development best practices](docs/DEVELOPMENT-WORKSPACE.md) for version-pinned source integration, Go Workspace, Skill discovery and upstream contributions.
