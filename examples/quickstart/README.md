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

## Durable task quickstart

Run `go run ./examples/quickstart/task` to print `Result: 42`. This entry point uses the public application API, unlike the original pure Go branch example. See the [application guide](../../docs/APPLICATION.md).

## Durable linear workflow

Run `go run ./examples/quickstart/pipeline` to declare two durable steps with `workflow.Flow` + `workflow.Transform` and execute through `stepharbor.RunFlow`. Prints `Hello, StepHarbor!`.
