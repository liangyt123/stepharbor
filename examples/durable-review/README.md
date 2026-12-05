# Durable review

Run the worker and callback endpoint from the module root. The default backend is SQLite.

```sh
go run ./examples/durable-review serve
```

In a second terminal, enqueue a job with a fresh ID.

```sh
go run ./examples/durable-review enqueue review-1
```

Once the worker logs the callback key, stop it with Ctrl+C and start it again with the same `serve` command. Run all commands from the same directory so they share `review.db`. Send the callback before the two-minute review deadline.

```sh
curl -fsS http://127.0.0.1:8090/callback \
  -H 'Content-Type: application/json' \
  -H 'X-Callback-Token: local-demo' \
  -d '{"job_id":"review-1","key":"review-1:review","payload":{"approved":true}}'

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

The worker stores checkpoints, callback events, and results in Redis. The named volume retains the AOF across container replacement. The adapter polls Redis and retains submitted jobs, events, and results without automatic expiry. Use a dedicated namespace and size Redis for the data you retain.
