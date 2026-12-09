# Streaming ETL

[简体中文](README.zh-CN.md)

[Examples](../README.md) · [Architecture](../../ARCHITECTURE.md)

## Run the demo

From the repository root (Go 1.25+, CGO and a C compiler):

```sh
go run ./examples/streaming-etl
```

Starts an HTTP service on port 8102. Submit individual records using the HTTP commands below. The three-phase, 128-record synthetic scenario is exercised by `go test`, with its load driver in `pipeline_test.go`; both paths use the same bound operation.

## Overview

A bounded source window feeds a persistent workflow and batched typed Operation. Three load phases share one worker service.

## Architecture

**[View generated architecture online](https://liangyt123.github.io/stepharbor/architecture-streaming-etl.html)** · [All example architectures](https://liangyt123.github.io/stepharbor/architectures.html)

Regenerate locally from the repository root: `python3 scripts/generate-example-architecture.py --example streaming-etl`. Open the generated local file `architecture/architecture.html` in a browser. The online preview reflects the latest successfully deployed main build; local generation reflects your current checkout.


**Reusable packages:** workflow, operation, batch, resource.

## Run

From the repository root with Go 1.25+; SQLite examples require CGO and a C compiler.

```sh
go test -v ./examples/streaming-etl
STEPHARBOR_SCENARIO_LOAD=1 go test -v ./examples/streaming-etl
```

## Expected behavior

Check every transformed row, exact aggregate, explicit backpressure and released memory permits.

## Boundaries

Finite synthetic closed-loop input; no Kafka, warehouse, continuous paced workload or hard heap cap.

## Additional notes

Bounded source windows feed a durable workflow using an Operation with
typed batching and an estimated-memory admission budget. It processes
low/high/recovery bursts without restarting the worker, checks every output
and exact aggregate, and tests explicit nonblocking backpressure. No
external Kafka or warehouse is required. The source is synthetic; this
is a finite closed-loop load, not an indefinite paced stream or an RSS
benchmark. The durable queue results are the demonstration sink, not an
exactly-once external sink contract.
Run `go test -v ./examples/streaming-etl` or set
STEPHARBOR_SCENARIO_LOAD=1 for the larger burst.

## Application contract

App.Use with stepharbor.WithComponent(lifecycle.Manage(op)) owns the batch Operation lifecycle. The source window controls backpressure; the Operation controls batching and estimated memory admission.

## HTTP

Submit individual raw records to a shared bounded batch operation. Results persist; metrics are process-local. The original windowed scenario remains a load test.

```sh
go run ./examples/streaming-etl
curl -fsS http://127.0.0.1:8102/records -H 'Content-Type: application/json' -d '{"id":"first","raw":" 21 "}'
curl -fsS http://127.0.0.1:8102/records/first
curl -fsS http://127.0.0.1:8102/metrics
go test ./examples/streaming-etl
```

Data directory: `ETL_DIR`.
