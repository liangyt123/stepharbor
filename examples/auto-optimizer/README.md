# Auto optimizer

[简体中文](README.zh-CN.md)

[Examples](../README.md) · [Architecture](../../ARCHITECTURE.md)

## Run the demo

From the repository root (Go 1.25+, CGO and a C compiler):

```sh
go run ./examples/auto-optimizer
```

Measures five configurations on an identical 48-job SQLite workload, prints measured throughput and selects the observed winner. Measurements are not production SLAs. Start with `main.go`; the scenario tests exercise the same domain implementation.

## Overview

Run five sequential real SQLite workflow trials in two search rounds; compare Auto, Latency and Throughput and explore concurrency.

## Architecture

**[View generated architecture online](https://liangyt123.github.io/stepharbor/architecture-auto-optimizer.html)** · [All example architectures](https://liangyt123.github.io/stepharbor/architectures.html)

Regenerate locally from the repository root: `python3 scripts/generate-example-architecture.py --example auto-optimizer`. Open the generated local file `architecture/architecture.html` in a browser. The online preview reflects the latest successfully deployed main build; local generation reflects your current checkout.


**Reusable packages:** workflow, worker, search, rank.

## Run

From the repository root with Go 1.25+; SQLite examples require CGO and a C compiler.

```sh
go test -v ./examples/auto-optimizer
```

## Expected behavior

Verify all 48 results per trial and report the observed throughput winner.

## Boundaries

Small closed-loop burst; observed result latency is an upper bound; no RSS hard limit or production-optimal claim.

## Additional notes

Real, sequential SQLite workflow bursts compare Auto, Latency and Throughput
profiles, then explore a higher concurrency for the observed winner.
The existing Search plan controls candidate budget and selects by measured
throughput using Rank. Each candidate has a disposable isolated queue.
The workload checks every result; no code is modified and no performance
threshold is asserted. Small CI samples, sequential result observation,
runner noise and queue prefill mean these are not production tuning advice.
No hard RSS or latency optimization is claimed. Run
`go test -v ./examples/auto-optimizer`.

## HTTP

Five measured trials on isolated 48-job SQLite workloads; one child worker avoids concurrent measurement within this service.

```sh
go run ./examples/auto-optimizer
curl -fsS http://127.0.0.1:8101/optimizations -H 'Content-Type: application/json' -d '{"id":"first"}'
curl -fsS http://127.0.0.1:8101/optimizations/first
go test ./examples/auto-optimizer
```

Data directory: `OPTIMIZER_DIR`.
