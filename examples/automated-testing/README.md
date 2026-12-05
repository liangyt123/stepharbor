# Automated testing

[简体中文](README.zh-CN.md)

[Examples](../README.md) · [Architecture](../../ARCHITECTURE.md)

## Overview

A durable test coordinator runs independent regression checks in parallel, retries only infrastructure failures once, preserves every attempt and produces a fail-closed release decision. An assertion failure is a test outcome, not a reason to retry until green.

## Architecture

```mermaid
flowchart TD
  A["Test suite"] --> B["Search Generate"]
  B --> C["Spawn parallel checks"]
  C --> D["Durable Join"]
  D --> E{"Infrastructure failure and retry left"}
  E -->|Yes| B
  E -->|No| F["Attempt history and report"]
  F --> G{"All final outcomes pass"}
  G -->|Yes| H["Release allowed"]
  G -->|No| I["Blocked"]
```

**Reusable packages:** search, orchestration, workflow, worker, queue.

## Run

From the module root with Go 1.24+ and CGO for SQLite. Other backends use the dedicated test environment variables in [SCENARIOS](../SCENARIOS.md).

```sh
go test -v ./examples/automated-testing
```

## Expected behavior

Four cases produce six attempts: a passing check, a genuine assertion failure, a simulated transient outage and a simulated persistent outage. Plans are reconstructed after the first durable spawn. A separate green suite verifies the positive gate. Tests cover SQLite, PostgreSQL, MySQL and standalone Redis.

## Boundaries

The sample checks a real integer parser but simulates infrastructure outages. It does not execute arbitrary commands, discover repository tests automatically, launch browsers, or deploy releases. A production runner may implement Check with an allowlisted isolated service. A timed-out or incomplete search must never authorize deployment.

## Test orchestration platform

The extended example uses a revision-bound matrix of environments and
ordered stages. Unit-stage failures block integration. Only a confirmed
terminal infrastructure outcome may be retried once; a lost or unresolved
remote execution blocks release and requires reconciliation. The runner is
an injected Executor; the workflow stores immutable Artifact references.

```mermaid
flowchart TD
  A["Revision and test matrix"] --> B["Unit stage"]
  B --> C["Parallel runner executions"]
  C --> D["Durable join and evidence"]
  D -->|Confirmed infrastructure failure| C
  D -->|Assertion or unresolved| F["Block release"]
  D -->|All pass| E["Integration stage"]
  E --> G["Parallel executions and gate"]
  G -->|All pass| H["Report and release allowed"]
  G -->|Not pass| F
```

- `platform.go`: matrix expansion, stage gating, selective retry, Executor
  adapter, callback inspection and Artifact verification.
- `platform_test.go`: four-backend HTTP fixture integration, replay of a
  completed remote call, seven green attempts and four blocked attempts,
  plus queued-execution callback/timeout unit checks.

The HTTP fixture runs a real parser assertion but simulates the environment labels and infrastructure outages. Its execution ledger is in memory. Production runners require durable idempotency, isolation, authenticated callbacks and an explicit timeout/cancellation protocol. A callback is only a wake-up signal; Inspect determines execution status. No real Go Test, Pytest, Playwright, container or deployment process is launched.

[CI run 47534958843](https://github.com/liangyt123/stepharbor/actions/runs/47534958843) verified both scenarios on all four backends at commit `e1f4b80`.
