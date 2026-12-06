# Group chat fan-out

[简体中文](README.zh-CN.md)

Simulate a 10,000-member group. Store each message body once, split delivery into ranges of at most 500 members, write durable online notification intents and let offline members page through shared history.

```sh
go run ./examples/group-chat
go test -v ./examples/group-chat
```

Requires Go 1.24+, CGO and a C compiler.

```mermaid
flowchart TD
  A[Validate membership and sequence] --> B[Store shared message]
  B --> C[Generate at most 20 shards]
  C --> D[Workers select online members]
  D --> E[Batch unique intents and terminal checkpoint]
  E --> F[Join receipts]
  B --> G[Offline paginated history]
```

## Read the code

- `main.go`: initialize SQLite and workers, submit two messages and verify results.
- `store.go`: membership, message identity, sequence constraints, batched intents and paginated history.
- `fanout.go`: parent shard policy, child execution and receipt aggregation.
- `chat_test.go`: shard boundaries, conflicting sends, repeated fan-out, application reopen, history pagination and nonmember rejection.

Expected result:

```text
Message 1: 20 shards; 5000 online intents
Message 2: 20 shards; 5000 online intents
History: 2 messages; delivery intents: 10000
Group chat demo complete
```

The demo also prints local elapsed time, not network delivery throughput. Twenty range tasks replace 10,000 individual member tasks in this fixture; this is a task-count comparison, not a measured speedup.

## Responsibilities and boundaries

StepHarbor provides bounded fan-out, parallel scheduling, durable joins and atomic SQL terminal effects. Domain code owns identity, membership, sequence, content and history visibility. An intent is not a client ACK or a delivery/read guarantee. Parallel completion order is not message order; clients should catch up by group sequence. Membership is static and contiguous, admission serialized within one process. Production needs database sequence allocation, membership snapshots, transactional outbox or atomic enqueue, gateway ACK/retry and history authorization policies. The demo explicitly submits fan-out after storing the message, leaving a crash gap; restart coverage reopens the app between runs, not abrupt process failure. No real WebSocket, AI members, moderation, recall or client acknowledgements.
