# Room recommendation

[简体中文](README.zh-CN.md)

[Examples](../README.md) · [Architecture](../../ARCHITECTURE.md)

## Overview

Recall a small catalog, filter by language/topic, rank by popularity, then rerank with live seat availability and latency.

## Architecture

```mermaid
flowchart TD
  A[Query] --> B[Retrieval]
  B --> C[Popularity]
  C --> D[Seats and latency]
  D --> E[Top 2]
```

**Reusable packages:** retrieval, matching, rank.

## Run

From the repository root with Go 1.24+; SQLite examples require CGO and a C compiler.

```sh
go run ./examples/room-recommendation
```

## Expected behavior

Two ranked available rooms from the fixture.

## Boundaries

In-memory catalog and simulated live data; no booking, concurrency reservation or network call.
