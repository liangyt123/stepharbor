# Postmatch / 帖子匹配

[Examples / 示例索引](../README.md) · [Architecture / 总架构](../../ARCHITECTURE.md)

## Overview / 概述

Normalize and moderate a post, understand content, recall and rerank personas, generate decisions, then apply interactions and finish.

对帖子做规范化、审核、内容理解、人物召回与精排，再生成决策、执行互动并完成任务。

## Architecture / 架构流程

```mermaid
flowchart TD
  A[Normalize 规范化] --> B[Moderate 审核]
  B -->|Accepted 通过| C[Understand 理解]
  B -->|Rejected or timeout 拒绝或超时| G[Finish 完成]
  C --> D[Match 召回精排]
  D --> E[Decide 决策]
  E --> F[Act 互动]
  F --> G
```

**Reusable packages / 复用模块:** workflow, matching, retrieval, rank, cache, operation, queue.

## Run / 运行

From the repository root with Go 1.24+; SQLite examples require CGO and a C compiler.

启动后通过下方 curl 提交带幂等 key 的帖子；替换 POST_ID 查询。设置 POSTMATCH_DEMO=1 使用本地服务，外部模式需要 SQL 目录与模型服务。

```sh
POSTMATCH_DEMO=1 go run ./examples/postmatch
go test -v ./examples/postmatch
```

## Expected behavior / 预期结果

Seeded demo personas and mock providers produce durable post outcomes.

通过预置人物和模拟模型服务生成持久化帖子处理结果。

## Boundaries / 能力边界

Local demo authentication/providers; production SQL catalog and model endpoints are external.

本地演示鉴权及模型服务；生产 SQL 目录与模型服务由外部提供。

## Detailed instructions / 详细使用说明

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
