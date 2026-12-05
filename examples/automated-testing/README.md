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

## Run

```sh
go test -v ./examples/automated-testing
```

Configure disposable services as described in [scenario validation](../SCENARIOS.md).

## Implementation

- `platform.go`: domain types, matrix expansion, stage gates, bounded retry, Executor and Artifact integration.
- `platform_test.go`: actual HTTP client with a trusted local fixture, four-backend scenarios, duplicate execution replay, callback and timeout checks.

Search and Workflow own orchestration; Worker and ChildStore own execution and durable joins. No additional test scheduler or legacy harness is needed. The scenarios verify seven green attempts, four blocked attempts and two attempts for a persistent outage (thirteen unique remote executions per backend).

## Boundaries

The runner checks a real integer parser, but Linux/Windows labels and infrastructure outages are simulated. The fixture ledger is in memory. A production provider needs durable idempotency, isolation, authenticated callbacks and a cancellation protocol. Callback payloads only wake the job; Inspect confirms execution status. No real Go Test, Pytest, Playwright, container or deployment process is launched.
