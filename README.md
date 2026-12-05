# StepHarbor

StepHarbor is a Go framework for typed, durable workflows with retries and asynchronous callbacks.

Define workflow state and permitted transitions in `workflow.Spec`. Run the graph directly in Go, or connect it to a durable queue and worker. The worker persists checkpoints in SQL or standalone Redis, supports callback-driven steps, and uses leases to recover interrupted work. `operation`, `batch`, and `scheduler` provide reusable execution primitives.

## Examples

| Example | What it demonstrates |
| --- | --- |
| [Agent Harness](examples/agent-harness/README.md) | Durable model/tool loop, human approval, retry and idempotent tool receipts |
| [Quickstart](examples/quickstart) | A typed workflow with branches and no external services |
| [Durable review](examples/durable-review/README.md) | Worker restart and HTTP callback resumption with SQLite or Redis |
| [Room recommendation](examples/room-recommendation) | Rank rooms by catalog popularity, then rerank using live seats and latency |
| [Voice matching](examples/voice-matching) | Select a voice partner using mutual language preferences, blocklists, and time spent waiting |
| [Voice room](examples/voice-room/README.md) | Recommend rooms, reserve a compatible pair, wait for joins, and grant points when the session ends |
| [Activity task](examples/activity-task) | Check an activity goal and grant points once using a durable workflow and a transactional effect |
| [Postmatch](examples/postmatch/README.md) | A complete post-processing and recommendation workflow, with seeded data and local demo providers |

Run the quickstart from the module root using Go 1.24 or later.

```sh
go run ./examples/quickstart
```

Run the new examples from the same directory.

```sh
go run ./examples/room-recommendation
go run ./examples/voice-matching
go run ./examples/activity-task
```

Room recommendation and voice matching use in-memory fixtures. Voice matching ends at partner selection. Live audio and concurrent partner reservation are outside the example. Voice room, activity task, the default durable review mode, and Postmatch in local demo mode use SQLite and require CGO and a C compiler. See the [usage guide](GUIDE.md) for more on workflow definitions, workers, batching, and caching.

## Worker configuration

Most applications need only a concurrency limit:

```go
w, err := plan.NewWorker(store, events, worker.Config{
    Concurrency: 8,
})
```

Optionally choose one workload preference: `Performance: worker.Latency`
for latency-sensitive requests, or `Performance: worker.Throughput` for
sustained batch workloads. The default, `worker.Auto`, chooses a measured
starting policy using store capabilities, then conservatively probes alternate
routes for effect-free transitions under sustained demand. No need to select individual Batch, Advance,
delay or dispatcher settings. See [performance configuration](GUIDE.md#worker-性能配置)
for the choices, guarantees and advanced compatibility controls.

## Source layout

Framework packages live under `src/` and use imports such as `stepharbor/src/workflow` and `stepharbor/src/queue/redis`. Runnable applications live under `examples/`. The root `go.mod` covers both.
