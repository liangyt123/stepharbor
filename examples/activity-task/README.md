# Activity task

[简体中文](README.zh-CN.md)

[Examples](../README.md) · [Architecture](../../ARCHITECTURE.md)

## Overview

A durable workflow checks a goal and grants 100 points using a grouped transactional effect with a unique activity/participant key.

## Architecture

```mermaid
flowchart TD
  A[Durable task] --> B[Check progress]
  B -->|Not met| C[Complete]
  B -->|Met| D[Grouped award effect]
  D --> E[Fenced commit]
```

**Reusable packages:** workflow, worker, queue/gorm, grouped effects.

## Run

From the repository root with Go 1.24+; SQLite examples require CGO and a C compiler.

```sh
go run ./examples/activity-task
go test -v ./examples/activity-task
```

## Expected behavior

Lin receives one award; Sam does not meet the goal. Duplicate requests are covered by scenario tests.

## Boundaries

SQLite CLI; integration tests cover SQL backends; real activity tracking is application-owned.
