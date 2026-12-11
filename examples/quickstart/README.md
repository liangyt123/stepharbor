# Typed workflow

[简体中文](README.zh-CN.md)

[Examples](../README.md) · [Architecture](../../ARCHITECTURE.md)

## Overview

A typed graph normalizes a name and chooses a declared branch. [The workflow](main.go) lists stages with `Flow` and declares allowed branches with `To`. `RunFlow` executes it through the durable runtime with a temporary SQLite database.

## Architecture

**[View generated architecture online](https://liangyt123.github.io/stepharbor/architecture-quickstart.html)** · [All example architectures](https://liangyt123.github.io/stepharbor/architectures.html)

Regenerate locally from the repository root: `python3 scripts/generate-example-architecture.py --example quickstart`. Open the generated local file `architecture/architecture.html` in a browser. The online preview reflects the latest successfully deployed main build; local generation reflects your current checkout.


**Reusable packages:** workflow.

## Run

From the repository root with Go 1.25+; SQLite examples require CGO and a C compiler.

```sh
go run ./examples/quickstart
```

## Expected behavior

Prints `Hello, StepHarbor!`. Both branches are covered by tests.

## Boundaries

RunFlow manages the durable worker; no manual step loop or external service is needed.

## Durable task quickstart

Run `go run ./examples/quickstart/task` to print `Result: 42`. This entry point uses the same public application API for a single task. See the [application guide](../../docs/APPLICATION.md).

## Durable linear workflow

Run `go run ./examples/quickstart/pipeline` to declare two deterministic transformations with `workflow.Flow` + `workflow.Compute` that can share a checkpoint and execute through `stepharbor.RunFlow`. Prints `Hello, StepHarbor!`.
