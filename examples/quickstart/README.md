# Typed workflow

[简体中文](README.zh-CN.md)

[Examples](../README.md) · [Architecture](../../ARCHITECTURE.md)

## Overview

A pure Go graph normalizes a name and chooses one declared branch. No queue or external service is used.

## Architecture

```mermaid
flowchart TD
  A[Input] --> B[Normalize]
  B -->|Nonempty| C[Greet]
  B -->|Empty| D[Default]
  C --> E[Result]
  D --> E
```

**Reusable packages:** workflow.

## Run

From the repository root with Go 1.24+; SQLite examples require CGO and a C compiler.

```sh
go run ./examples/quickstart
```

## Expected behavior

Prints Hello, StepHarbor! and Hello, world!.

## Boundaries

This calls Plan.Execute directly, not a durable worker.
