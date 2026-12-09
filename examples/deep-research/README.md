# Deep research

[简体中文](README.zh-CN.md)

[Examples](../README.md) · [Architecture](../../ARCHITECTURE.md)

## Run the demo

From the repository root (Go 1.25+, CGO and a C compiler):

```sh
go run ./examples/deep-research
```

Starts a request-driven HTTP service on port 8097; submit a depth-two request to obtain four illustrative leaf topics and a completion report. Start with `main.go` and `dag.go`; the recursive-tree implementation is a separate regression scenario.

## Overview

In the recursive-tree regression scenario, a bounded root creates two recursive subquestions, each creating two leaves; a single recursive child worker must finish without blocking on joins.

## Architecture

**[View generated architecture online](https://liangyt123.github.io/stepharbor/architecture-deep-research.html)** · [All example architectures](https://liangyt123.github.io/stepharbor/architectures.html)

Regenerate locally from the repository root: `python3 scripts/generate-example-architecture.py --example deep-research`. Open the generated local file `architecture/architecture.html` in a browser. The online preview reflects the latest successfully deployed main build; local generation reflects your current checkout.


**Reusable packages:** workflow, orchestration, ChildStore.

## Run

From the repository root with Go 1.25+; SQLite examples require CGO and a C compiler.

```sh
go test -v ./examples/deep-research
```

## Expected behavior

Depth two, four ordered leaves and recreated plan after initial spawn.

## Boundaries

Fixed depth and synthetic evidence; this example does not exercise recursive cancellation or hierarchical budget propagation.

## Additional notes

A root decomposes into two subquestions, each spawning two evidence leaves.
The recursive child workflow uses the same join-aware store as its leaf
jobs, with a single worker. Durable waits must release execution capacity
or the tree cannot finish. The root plan is recreated after the first spawn.
Tests check complete, ordered lineage on SQLite, PostgreSQL, MySQL and Redis.
Depth is explicitly bounded; this example does not exercise recursive cancellation or shared budget
propagation. No live model or web retrieval is used.
Run `go test -v ./examples/deep-research`.

The recursive workflow uses `orchestration.SpawnWait`, the same typed fan-out helper as Search. It supplies only domain questions and validates evidence lineage.

The regression scenario uses `stepharbor.RunTree` for binding, startup, waiting and cleanup; recursive policy lives in `research_test.go`. The HTTP entry point uses `BindDAG`.

## HTTP service

Startup initializes storage and registers workflows without submitting jobs. Recursive synthetic research, bounded depth 0–2; returns leaf identities rather than retrieved evidence.

```sh
go run ./examples/deep-research
curl -fsS http://127.0.0.1:8097/researches -H 'Content-Type: application/json' -d '{"id":"first","depth":2}'
curl -fsS http://127.0.0.1:8097/researches/first
go test ./examples/deep-research
```

Set RESEARCH_DIR to change the persistent data directory. The HTTP service now uses the DAG path described below; underlying recursive-tree scenario tests remain.

### DAG service

The HTTP service now binds an independent DAG. One shared context node feeds all leaf questions; subquestion nodes merge ordered evidence and the root preserves the original result shape. Submission identity and graph admission commit in one SQL transaction. The original recursive-tree scenarios remain as regression tests. Use a fresh RESEARCH_DIR for this example version: old tree-backed HTTP run records are not migrated automatically.
