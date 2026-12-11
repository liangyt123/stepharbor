# Postmatch

[简体中文](README.zh-CN.md)

[Examples](../README.md) · [Architecture](../../ARCHITECTURE.md)

## Overview

Normalize and moderate a post, understand content, recall and rerank personas, generate decisions, then apply interactions and finish.

## Architecture

**[View generated architecture online](https://liangyt123.github.io/stepharbor/architecture-postmatch.html)** · [All example architectures](https://liangyt123.github.io/stepharbor/architectures.html)

Regenerate locally from the repository root: `python3 scripts/generate-example-architecture.py --example postmatch`. Open the generated local file `architecture/architecture.html` in a browser. The online preview reflects the latest successfully deployed main build; local generation reflects your current checkout.


**Reusable packages:** workflow, matching, retrieval, rank, similarity, cache, operation, queue.

## Run

From the repository root with Go 1.25+; SQLite examples require CGO and a C compiler.

```sh
POSTMATCH_DEMO=1 go run ./examples/postmatch
go test -v ./examples/postmatch
```

## Expected behavior

Seeded demo personas and mock providers produce durable post outcomes.

## Boundaries

Local demo authentication/providers; production SQL catalog and model endpoints are external.

## Detailed instructions

Postmatch runs a durable workflow for post normalization, moderation, content understanding, recommendation, and interactions. This example is adapted from `cmd/postmatchv2` in the source project.

The workflow graph shows one `match` step. Inside it, `retrieveCandidates` scans the SQL catalog and keeps up to 50 candidates by vector similarity. `rerankCandidates` batch-loads their memories and scores each candidate using coarse similarity (60%), topic match (25%), and memory similarity (15%). It keeps up to three candidates whose score is at least 0.5.

`matching` composes the stages, `retrieval` performs the sharded scan and coarse selection, and `rank` supplies generic Top-K operations.

## Local demo

From the module root, start the API and worker. The demo creates `postmatch.db`, seeds two sample personas, and starts local providers for moderation, understanding, and decisions.

```sh
POSTMATCH_DEMO=1 go run ./examples/postmatch
```

Submit a post with a fresh idempotency key.

```sh
curl -fsS http://127.0.0.1:8080/v1/posts \
  -H 'Authorization: Bearer demo-user' \
  -H 'Idempotency-Key: demo-1' \
  -H 'Content-Type: application/json' \
  -d '{"text":"I am learning Go"}'
```

Replace `POST_ID` with the returned ID to fetch the post.

```sh
curl -fsS http://127.0.0.1:8080/v1/posts/POST_ID \
  -H 'Authorization: Bearer demo-user'
```

Query again after the worker has finished if the post is still processing. Include `[reject]` in the text and use a new idempotency key to exercise rejection. Browse to `http://127.0.0.1:8080/workflow` to view the graph.

## External services

Run with `POSTMATCH_DEMO` unset to connect to your own SQL catalog and providers. Set `DB_DRIVER` to `postgres` or `mysql` and supply `DB_DSN`. Populate `recommend_personas` and `recommend_memories` through your catalog pipeline.

Configure `UNDERSTAND_URL`, `DECIDE_URL`, and `REVIEW_URL`. These services expose `/understand`, `/decide`, and `/moderate/start`. The review service posts its result to `CALLBACK_URL` and sends `CALLBACK_TOKEN` in the `X-Callback-Token` header. The included API uses demo authentication.

When upgrading an existing example database, stop old Postmatch workers before starting the new version. Startup updates unfinished `postmatch.recall` checkpoints to `postmatch.match` so those jobs remain resumable.

## Runtime and shutdown contract

Engine supervises model operations, workers and the HTTP service together. HTTP failures propagate to the runtime and cancel sibling components. Clients allocated during startup are also closed on return.

Memory vectors use a version-scoped Ristretto SWR cache with a one-minute soft TTL, five-minute hard TTL and an estimated 32 MiB vector cost budget (not an RSS cap). Missing vectors are cached as empty results; publish updated memory under a new version. Engine manages refresh lifecycle. Foreground loads reuse the active worker's database permit; background refresh shares the Engine database lane and retains its bounded worker limit. The reusable plugins/cache/vectors VersionedVectors constructor owns the cache assembly; the application supplies only capacity and the authoritative loader.

Read [`workflow.go`](workflow.go) for the ordered `workflow.Flow` stage list and its Go handlers. A successful stage advances to the next one. `Await` waits for the moderation callback. A rejection or timeout completes the workflow at moderation with status `rejected`. `matching.go` defines recall and reranking, `api.go` creates and enqueues a post in one transaction, and `main.go` assembles the runtime.
