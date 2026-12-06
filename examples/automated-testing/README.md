# Automated testing

[简体中文](README.zh-CN.md)

[Examples](../README.md) · [Architecture](../../ARCHITECTURE.md)

## Overview

A single revision-bound test platform expands environment matrices, executes stages in order, and collects immutable evidence from an external runner. A failed stage blocks the next stage. Only confirmed infrastructure failures may be retried once; assertion failures and unresolved remote executions block release.

```mermaid
flowchart TD
  A["Revision and test matrix"] --> B["Generate stage cases"]
  B --> C["Parallel Executor calls"]
  C --> D["Join and verify artifacts"]
  D -->|Confirmed infrastructure failure, retry available| B
  D -->|Assertion failure or unresolved| E["Block release"]
  D -->|All pass| F{"More stages?"}
  F -->|Yes| B
  F -->|No| G["Release allowed"]
```

## Quickstart

Run from the repository root (Go 1.24+, CGO and a C compiler for SQLite):

```sh
go run ./examples/automated-testing
go run ./examples/automated-testing -transient
go run ./examples/automated-testing -regression
go run ./examples/automated-testing -outage
```

The default run succeeds without fault injection. The transient demo also succeeds after one retry. Regression and outage demonstrate a blocked release and return nonzero. The CLI prints attempts, stage summaries and an evidence directory. Expected successful summary:

```text
Pipeline: commit-001 (simulated runner)
unit         8/8 passed
integration  4/4 passed
e2e          2/2 passed
Rounds: 3; attempts: 14; search status: converged
Release: APPROVED
```

The environments and stage names are demonstration labels; the actual checks parse integers. The optional `-transient` run injects one initial Linux infrastructure failure and retries only that case (4 rounds, 15 attempts). Assertions block subsequent stages; persistent infrastructure failure blocks release after one retry. SQLite checkpoints and artifacts are retained in the printed temporary directory; remove it after inspection.

## Reading order

- `main.go`: declare the revision, stages and environment matrix, call runPipeline and print the report.
- `pipeline.go`: domain orchestration policy, Executor and Artifact integration.
- `runner.go`: simulated runner served over loopback HTTP.
- `pipeline_test.go`: original four-backend scenarios, execution replay, callbacks and timeout checks.

Run the original integration coverage:

```sh
go test -v ./examples/automated-testing
```

For other backends see [scenario validation](../SCENARIOS.md). The CLI does not expose a cross-process recovery command; a production runner needs a durable ledger.

## Boundaries

The runner checks a real integer parser, but Linux/Windows labels and infrastructure outages are simulated. The fixture ledger is in memory. A production provider needs durable idempotency, isolation, authenticated callbacks and a cancellation protocol. Callback payloads only wake the job; Inspect confirms execution status. No real Go Test, Pytest, Playwright, container or deployment process is launched.
