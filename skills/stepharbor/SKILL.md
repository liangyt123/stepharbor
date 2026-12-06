---
name: stepharbor
description: Build, inspect or operate durable Go workflows, task trees, bounded search and dependency DAGs using StepHarbor. Use when choosing an orchestration model, implementing a Go application with retries or checkpoints, or calling a configured StepHarbor capability through the local operator service or configured MCP adapter.
---

# StepHarbor

Use the existing runtime. Do not introduce a second scheduler or duplicate durable execution state.

## Choose the smallest model

- Task / BindTask: one independently retryable operation.
- Workflow / Bind: typed internal transitions, waits and branching.
- FanOut: one bounded parallel batch with a collector.
- Tree / BindTree: recursive ownership and join.
- Search / BindSearch: bounded Generate / Update / Stop decisions, partial-failure evaluation.
- DAG / BindDAG: dependencies across workflow instances, multiple parents, shared evidence and append-only expansion.

Read [development reference](references/development.md) before generating code and [operator reference](references/operator.md) before calling a service.

## Operating an existing service

Only use explicitly configured local endpoints and registered capabilities. List then describe before submitting; inspect schema, limits and operation semantics. Validate a new graph before submitting it with a stable user-scoped run ID. Never send arbitrary source code, shell commands, unapproved secrets or unrelated user data.

Use status and result after submission. A completed graph can contain failed, cancelled or blocked nodes; inspect individual statuses and successful values. Reconcile the same run ID after an ambiguous request; do not generate a fresh ID to bypass duplicates. Append only previously undeclared nodes with dependencies on earlier nodes. Seal an open graph once expansion is complete. Cancellation is a destructive action; obtain appropriate user authorization and explain that external effects cannot be undone.

Do not claim an operation succeeded based on an HTTP status or tool call alone; inspect the structured error and persisted state.

## Developing applications

Bind plans before Start. Keep business policies typed, use the same queue/worker and preserve transaction boundaries. Use a stable workflow name/version; bump version for incompatible state semantics. Keep external effects idempotent. Use disposable test databases. Run focused tests, then go test ./... and relevant backend tests before claiming implementation is complete.
