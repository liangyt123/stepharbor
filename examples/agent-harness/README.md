# AI Agent Harness

[简体中文](README.zh-CN.md)

[Examples](../README.md) · [Architecture](../../ARCHITECTURE.md)

## Overview

A model proposes actions; the workflow enforces a whitelist, maximum turns and human approval for publish. Tool receipts provide the mock side-effect boundary.

## Architecture

```mermaid
flowchart TD
  A[Model] --> B{Action}
  B -->|Lookup| D[Tool]
  B -->|Publish| C[Durable approval]
  C -->|Approved| D
  C -->|Denied or timeout| E[Stop]
  D --> A
  B -->|Answer or limit| E
```

**Reusable packages:** workflow, worker, queue, callbacks.

## Run

From the repository root with Go 1.24+; SQLite examples require CGO and a C compiler.

```sh
go test -v -run TestAgentHarnessScenario ./examples/agent-harness
```

## Expected behavior

Approval, rejection, timeout, restart and duplicate tool receipts are checked in integration tests.

## Boundaries

Mock model and tool. Turn limit is not a token or financial budget.

## Detailed instructions

A small durable model/tool loop. The model proposes actions, but the harness
enforces a whitelist, turn budget and human approval before publishing.
The mock tool's durable receipt is its entire side effect; real tools must
implement their own idempotency contract. No API key or live model required.

Open two terminals from the repository root (Go 1.24+, CGO for SQLite):

```sh
go run ./examples/agent-harness serve
```

```sh
go run ./examples/agent-harness enqueue demo-1 "Research Go worker scheduling"
# Copy the approval key printed by serve.
go run ./examples/agent-harness approve demo-1 <KEY> yes
go run ./examples/agent-harness result demo-1
```

Stop/restart serve with the same AGENT_DB file to resume. Use a fresh ID for
each new task. The CLI is a local trusted operator interface, not a public
authenticated service. The example uses SQLite; the tests exercise SQLite,
PostgreSQL, MySQL and Redis. Implement Model and Tool to connect a real
provider; never execute arbitrary model-generated commands as tools.
The turn limit is not a token or spending limit.

```sh
go test -v -run TestAgentHarnessScenario ./examples/agent-harness
STEPHARBOR_SCENARIO_LOAD=1 go test -v -run TestAgentHarnessScenario ./examples/agent-harness
```

## Runtime and shutdown contract

The serve command registers the durable workflow with Engine and shares its resource coordinator. Enqueue, approve and result remain independent storage clients with unchanged task IDs and cross-process protocol.

For a new database, complete schema initialization in one process before starting additional CLI commands or workers. Do not run automatic migrations concurrently. Production deployments should perform DDL in a separate migration step.

The reusable agent loop, tool policy and durable approval are supplied by [plugins/harness](../../plugins/harness/README.md). This example configures the business policy and mock model/tools. DeepSeek interoperability remains a proposal.
