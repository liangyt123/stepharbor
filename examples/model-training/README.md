# Model training

[简体中文](README.zh-CN.md)

[Examples](../README.md) · [Architecture](../../ARCHITECTURE.md)

## Run the demo

From the repository root (Go 1.24+, CGO and a C compiler):

```sh
go run ./examples/model-training
```

Submits four simulated training configurations, admits work through an estimated 8 GiB capacity, waits on durable callbacks, and prints the best model (c). No GPU is required. Remove the printed artifact directory after inspection. Start with `main.go`; the scenario tests exercise the same domain implementation.

## Overview

Four asynchronous mock jobs persist callback waits. Weighted resource admission permits two 4 GiB simulations under an estimated 8 GiB limit.

## Architecture

```mermaid
flowchart TD
  A[Submit training] --> B[Durable wait]
  A --> C[Weighted admission]
  C --> D[Mock trainer]
  D --> E[Artifact]
  E --> F[Callback]
  F --> B
  B --> G[Result]
```

**Reusable packages:** workflow.Async, resource, artifact, queue.Events.

## Run

From the repository root with Go 1.24+; SQLite examples require CGO and a C compiler.

```sh
go test -v ./examples/model-training
```

## Expected behavior

Check stable submission keys, duplicate callbacks, permit release, artifact verification and best synthetic loss.

## Boundaries

Local in-memory provider and estimated resource units; no real GPU allocation or durable external execution ledger.

## Additional notes

Four jobs submit idempotent requests to a deterministic simulator and
persist callback waits before any training finishes. A recreated plan
resumes from durable events, including duplicate callbacks. A local
weighted Resource budget admits two simulated 4 GiB jobs under an 8 GiB
limit, and releases permits after completion. Artifact references preserve
mock checkpoints; a single worker can resume every completion.

No GPU, real training, distributed GPU allocator, or durable external
execution ledger is implemented. The mock provider is in-memory, while
the workflow queue is durable. Production execution requires a real
idempotent provider and distributed resource/usage reconciliation.
Run `go test -v ./examples/model-training`.

The simulator now implements `executor.Executor`, the same boundary as automated testing and scientific discovery. It records a stable execution ID and immutable specification, publishes a report artifact, and emits one wake-up callback. The scenario test deliberately delivers duplicates. The workflow reads the trusted status via Inspect; the callback cannot supply a verdict. The simulator does not provide actual remote cancellation or a persistent provider ledger.

## Application contract

Bind, SubmitBatch, Signal and Await connect the training plan. Configurations in one batch share a deadline. Simulator work has a cancellable scope and is joined on return.

Read `training.go` for the business plan, `main.go` for submission and results, `simulator.go` for the local provider and resource simulation, and `finish.go` for the completion protocol.
