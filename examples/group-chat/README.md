# Group chat service

**[View generated architecture online](https://liangyt123.github.io/stepharbor/architecture-group-chat.html)** · [All example architectures](https://liangyt123.github.io/stepharbor/architectures.html)

Regenerate locally from the repository root: `python3 scripts/generate-example-architecture.py --example group-chat`. Open the generated local file `architecture/architecture.html` in a browser. The online preview reflects the latest successfully deployed main build; local generation reflects your current checkout.

[简体中文](README.zh-CN.md)

Run a local HTTP service with a static 10,000-member demo group. SQLite stores shared message bodies, membership, jobs and unique notification intents. Startup creates tables and seeds membership only when empty; it does not send messages. An existing database must retain its original membership size.

```sh
go run ./examples/group-chat
curl -fsS http://127.0.0.1:8092/groups/demo/messages -H 'Content-Type: application/json' -d '{"id":"m1","seq":1,"from":1,"body":"Hello"}'
curl -fsS http://127.0.0.1:8092/messages/m1/status
curl -fsS 'http://127.0.0.1:8092/groups/demo/messages?user=1'
go test -v ./examples/group-chat
```

Use a fresh message ID and next sequence for subsequent messages. Set CHAT_DB to choose another database. The POST returns 202 after atomic message and job commit; status returns 202 while pending and 200 with the joined result when done. Identical retries return 202; conflicting identity or sequence returns 409. The default service is loopback-only and trusts the caller's demo member identity.

Read main.go (service startup), service.go (initialization and atomic admission), api.go (HTTP requests), store.go (domain rules), fanout.go (bounded shard execution), api_test.go (requests and reopen), and chat_test.go (low-level replay and history checks).

StepHarbor provides durable fan-out, joins, SQL submission and terminal effects. Domain code owns identity, sequence and membership. Each shard has at most 500 members; 10,000 members produce at most 20 shards. Online intents are not device ACKs. No real WebSocket, authentication, dynamic membership or distributed sequence allocation. Admission is serialized in one process. Reopen tests are graceful, not process-kill tests. Existing orphan messages from the former non-atomic demo are not silently repaired.
