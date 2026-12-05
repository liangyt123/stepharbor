# Voice matching

[简体中文](README.zh-CN.md)

[Examples](../README.md) · [Architecture](../../ARCHITECTURE.md)

## Overview

Choose the longest-waiting available speaker whose requested languages and blocklists are mutually compatible.

## Architecture

```mermaid
flowchart TD
  A[Requester] --> B[Recall]
  B --> C[Mutual preferences]
  C --> D[Waiting time]
  D --> E[Partner]
```

**Reusable packages:** matching, rank.

## Run

From the repository root with Go 1.24+; SQLite examples require CGO and a C compiler.

```sh
go run ./examples/voice-matching
```

## Expected behavior

Lin matches with Riley in the demo.

## Boundaries

Selection only; not durable reservation, audio transport or session management.
