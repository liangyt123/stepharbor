# Business scenario validation

The synthetic Redis throughput benchmark is not a substitute for application
validation. These tests execute the actual example workflow and application SQL
against SQLite, PostgreSQL and MySQL (CI provides disposable test services).

| Scenario | Normal test | Load test | Correctness |
|---|---:|---:|---|
| Postmatch | 12 posts | 120 posts | HTTP submission, repeated idempotency key, moderation callbacks, rejected posts, SQL retrieval, composite memory key, final status and interaction count |
| Voice room | 12 sessions | 120 sessions | concurrent duplicate joins, concurrent leaves, exactly-once awards, seat and speaker release |
| Activity task | 30 jobs | 600 jobs | duplicate award requests, unmet goals, unique awards, result validation |

Run from the module root:

```sh
go test -v -count=1 ./examples/...
STEPHARBOR_SCENARIO_LOAD=1 go test -v -count=1 -run 'Test(VoiceRoom|Activity|Postmatch)SQLScenario' ./examples/...
```

Set STEPHARBOR_POSTGRES_TEST_DSN and STEPHARBOR_MYSQL_TEST_DSN to dedicated,
disposable test databases. **Do not use production databases:** fixtures drop
example tables before and after each scenario. SQLite uses temporary files.
The load test is a bounded concurrent burst, not a paced QPS benchmark.
SCENARIO_REPORT lines include measured throughput. CI also runs the tests
under the race detector at normal scale. Local provider calls simulate AI
services; no real LLM latency or external API rate limits are included.
