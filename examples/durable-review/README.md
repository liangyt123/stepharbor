# Durable review

[简体中文](README.zh-CN.md)

[Examples](../README.md) · [Architecture](../../ARCHITECTURE.md)

## Overview

A worker starts an asynchronous review, persists its callback key and deadline, and resumes after an event or timeout even after restart.

## Architecture

**[View generated architecture online](https://liangyt123.github.io/stepharbor/architecture-durable-review.html)** · [All example architectures](https://liangyt123.github.io/stepharbor/architectures.html)

Regenerate locally from the repository root: `python3 scripts/generate-example-architecture.py --example durable-review`. Open the generated local file `architecture/architecture.html` in a browser. The online preview reflects the latest successfully deployed main build; local generation reflects your current checkout.


**Reusable packages:** workflow.Async, queue.Events, httpkit, worker.

## Run

From the repository root with Go 1.25+; SQLite examples require CGO and a C compiler.

```sh
go run ./examples/durable-review serve
```

## Expected behavior

Use the multi-terminal instructions below to observe approved, rejected or timed out.

## Boundaries

Local demo token only; production endpoints require real authentication.

## Detailed instructions

Run the worker and callback endpoint from the module root. The default backend is SQLite.

```sh
go run ./examples/durable-review serve
```

In a second terminal, enqueue a job with a fresh ID.

```sh
go run ./examples/durable-review enqueue review-1
```

Once the worker logs the callback key, stop it with Ctrl+C and start it again with the same `serve` command. Run all commands from the same directory so they share `review.db`. Copy the exact logged callback key (the initial visit is normally review-1:review:0:0). Send the callback before the two-minute review deadline.

```sh
curl -fsS http://127.0.0.1:8090/callback \
  -H 'Content-Type: application/json' \
  -H 'X-Callback-Token: local-demo' \
  -d '{"job_id":"review-1","key":"review-1:review:0:0","payload":{"approved":true}}'

go run ./examples/durable-review result review-1
```

The result is `approved` once the worker processes the event. Send `"approved":false` for a fresh job to try rejection, or let the deadline pass to get `timed out`.

## Redis backend

Point all terminals running the example at the same standalone Redis instance and prefix. For local development, start a Redis 7 container with AOF enabled.

```sh
docker run --rm --name stepharbor-review-redis -p 127.0.0.1:6379:6379 \
  -v stepharbor-review-data:/data redis:7-alpine \
  redis-server --appendonly yes --maxmemory-policy noeviction
```

Export these variables in both terminals and repeat the commands above. Use a fresh job ID when repeating the demo on the same backend.

```sh
export REVIEW_STORE=redis
export REDIS_URL=redis://127.0.0.1:6379/0
export REVIEW_REDIS_PREFIX=durable-review
```

The worker stores checkpoints, callback events, and results in Redis. The named volume retains the AOF across container replacement. The adapter polls Redis and retains submitted jobs, events, and results by default; optional completed-job retention is available in the adapter but not enabled by this CLI. Use a dedicated namespace and size Redis for the data you retain.

## Runtime and shutdown contract

Lifecycle Group supervises the durable worker and callback HTTP service. Enqueue and result remain independent processes with unchanged task IDs.

For a new database, complete schema initialization in one process before starting additional CLI commands or workers. Do not run automatic migrations concurrently. Production deployments should perform DDL in a separate migration step.

The serve path uses Engine to register the workflow and HTTP service with shared resources and lifecycle management. Low-level submission and callback APIs intentionally preserve raw job IDs and existing cross-process storage compatibility.

## Verify a crash without redoing committed work

Unlike the graceful stop above, this executable example terminates a worker
inside the second stage, before it can commit. Run from the repository root:

```sh
go test ./examples/durable-review -run '^TestCommittedStageSurvivesProcessExit$' -count=1 -v
```

The replacement binds the same flow and awaits the existing ID in the same
SQLite file. It does not call Submit. A separate observation file must show
`prepare(7)` once and `apply(21)` twice, with final result `22`. This
illustrates a committed Transform checkpoint, not exactly-once external
effects: the interrupted stage may run again and must tolerate retries.
