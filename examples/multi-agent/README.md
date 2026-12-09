# Multi-agent review

[简体中文](README.zh-CN.md)

[Examples](../README.md) · [Architecture](../../ARCHITECTURE.md)

## Run the demo

From the repository root (Go 1.25+, CGO and a C compiler):

```sh
go run ./examples/multi-agent
```

Rule-based reviewers request tests and rollback; the revised proposal reaches consensus in two rounds. Start with `main.go`; the scenario tests exercise the same domain implementation.

## Overview

Two deterministic review roles independently evaluate a release draft, return feedback, and repeat until both approve or limits are reached.

## Architecture

**[View generated architecture online](https://liangyt123.github.io/stepharbor/architecture-multi-agent.html)** · [All example architectures](https://liangyt123.github.io/stepharbor/architectures.html)

Regenerate locally from the repository root: `python3 scripts/generate-example-architecture.py --example multi-agent`. Open the generated local file `architecture/architecture.html` in a browser. The online preview reflects the latest successfully deployed main build; local generation reflects your current checkout.


**Reusable packages:** search, orchestration, workflow.

## Run

From the repository root with Go 1.25+; SQLite examples require CGO and a C compiler.

```sh
go test -v ./examples/multi-agent
```

## Expected behavior

Two rounds, four reviews, correctness and rollback feedback applied before consensus.

## Boundaries

Rule-based roles, not actual LLM collaboration or human authorization.

## Additional notes

Two independent deterministic review roles check a draft in parallel. The
coordinator applies feedback and repeats until both approve or the bounded
search limit is reached. Failed reviews cannot silently approve. The
ordered durable receipts preserve reviewer identity and feedback.
This demonstrates collaboration and a consensus gate, not an LLM quality
benchmark or a human approval substitute. Run
`go test -v ./examples/multi-agent`.

## HTTP service

Startup initializes storage and registers workflows without submitting jobs. Rule-based correctness and risk reviewers revise a submitted proposal; no real LLM calls.

```sh
go run ./examples/multi-agent
curl -fsS http://127.0.0.1:8098/reviews -H 'Content-Type: application/json' -d '{"id":"first","draft":"release plan"}'
curl -fsS http://127.0.0.1:8098/reviews/first
go test ./examples/multi-agent
```

Set AGENT_REVIEW_DIR to change the persistent data directory. The previous command-line automatic scenario is now triggered through HTTP; underlying scenario tests remain.
