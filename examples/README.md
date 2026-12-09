# Examples

[简体中文](README.zh-CN.md)

Twenty-one executable examples demonstrate distinct computation patterns. Each includes run instructions, expected behavior, and boundaries. Architecture reports are generated from the current source, not maintained as README drawings.

Run `python3 scripts/generate-example-architecture.py` from the repository root (Go toolchain, Python 3.9+, Graphviz `dot` required). Open `examples/<name>/architecture/architecture.html`; use `--example math-discovery` for one example. Self-CI compares independently generated reports and the website publishes the same generated documents. Reports are local build outputs, not checked-in drawings.

| Example | Pattern | Entry point |
|---|---|---|
| [Quickstart](quickstart/README.md) | Typed branches | `go run ./examples/quickstart` |
| [Room recommendation](room-recommendation/README.md) | Recall and rerank | `go run ./examples/room-recommendation` |
| [Voice matching](voice-matching/README.md) | Mutual matching | `go run ./examples/voice-matching` |
| [Activity task](activity-task/README.md) | Transactional awards | `go run ./examples/activity-task` |
| [Agent harness](agent-harness/README.md) | Tool loop and approval | `bash examples/agent-harness/demo.sh` |
| [Durable review](durable-review/README.md) | Callbacks and restart | `go run ./examples/durable-review serve` |
| [Postmatch](postmatch/README.md) | Content pipeline | `POSTMATCH_DEMO=1 go run ./examples/postmatch` |
| [Voice room](voice-room/README.md) | Reservation and lifecycle | `go run ./examples/voice-room` |
| [Scientific discovery](scientific-discovery/README.md) | Adaptive Search + evidence DAG | `go run ./examples/scientific-discovery` |
| [Mathematical research](math-discovery/README.md) | User-topic DAG + bounded arithmetic checks | `python3 examples/math-discovery/scripts/deploy.py explore math-001 --topic "Fermat"` |
| [Market intelligence](market-intelligence/README.md) | Point-in-time evidence | `go run ./examples/market-intelligence` |
| [Auto optimizer](auto-optimizer/README.md) | Measured configuration search | `go run ./examples/auto-optimizer` |
| [Deep research](deep-research/README.md) | Shared evidence DAG; recursive tree scenarios | `go run ./examples/deep-research` |
| [Streaming ETL](streaming-etl/README.md) | Batching and backpressure | `go run ./examples/streaming-etl` |
| [Multi-agent](multi-agent/README.md) | Review and revision | `go run ./examples/multi-agent` |
| [Model training](model-training/README.md) | Async resource admission | `go run ./examples/model-training` |
| [Automated testing](automated-testing/README.md) | DAG test matrix and release gates | `go run ./examples/automated-testing` |
| [Self-CI](self-ci/README.md) | Real engineering check orchestration | `go run ./examples/self-ci` |
| [Payment workflow](payment/README.md) | Async settlement, reconciliation and refunds | `go run ./examples/payment` |
| [Group chat](group-chat/README.md) | Sharded fan-out and offline history | `go run ./examples/group-chat` |
| [Data-driven workflow](data-driven-workflow/README.md) | Versioned definitions compiled into registered DAG capabilities | `go run ./examples/data-driven-workflow` |

`internal/exampletest` is shared example-test glue built on the repository's `internal/scenariotest`; it is neither an application nor a public API. Use disposable test databases only. `internal/demoruntime` is shared local SQLite and worker assembly for runnable examples; it is not a second execution engine or a public API.

[Architecture](../ARCHITECTURE.md) · [Validation](SCENARIOS.md) · [Performance](PERFORMANCE.md)

## Choosing an API

- One-shot computations: RunTask, RunFlow, RunSearch, RunTree.
- Long-running or composed applications: Open / Bind / Start / Close, with WithApp for scoped ownership.
- Payment, activity and chat retain transactional effects and durable boundaries.
- Automated testing and deep research HTTP services use BindDAG; older Search and Tree scenarios remain regression tests.
- Scientific discovery retains Search for experiment selection and explicitly submits an evidence-verification DAG.
- Cross-process approval and atomic business submission retain low-level queue interfaces; stateless recommendation and matching need no durable worker.

Advanced examples need not use identical APIs; choose the smallest interface that preserves business semantics.

## Example conventions

Prefer the public application facade for ordinary durable workflows. Keep the default command focused on one realistic use case; put deliberate duplicate submissions, restarts and fault injection in tests or clearly named opt-in demos. Retain essential domain validation and lightweight smoke checks relied on by integration tests. Label synthetic providers and advanced low-level examples explicitly. Do not remove transaction, identity or recovery boundaries merely to shorten code.

The cross-process agent and review commands intentionally retain raw queue IDs; voice-room and postmatch retain transaction-bound enqueue. They use Engine for serving rather than replacing these contracts with RunFlow.

Service examples initialize schema and optional demo seed data without submitting business jobs. API tests start the same service against isolated databases and drive normal and duplicate requests. Keep lower-level recovery tests for fault cases not expressible through HTTP.
