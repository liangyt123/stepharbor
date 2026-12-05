# Postmatch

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
