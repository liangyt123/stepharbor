# Voice room / 语音房

[Examples / 示例索引](../README.md) · [Architecture / 总架构](../../ARCHITECTURE.md)

## Overview / 概述

Recommend rooms, reserve a mutually compatible pair and two seats atomically, wait for joins, then release capacity and award points on leave.

推荐房间，原子预留兼容配对和两个座位，等待双方加入，离开时释放容量并发放积分。

## Architecture / 架构流程

```mermaid
flowchart TD
  A[Recommend 推荐] --> B[Match partner 配对]
  B --> C[Reserve and enqueue 原子预留]
  C --> D[Wait for joins 等待加入]
  D -->|Both joined 双方加入| E[Active 会话]
  D -->|Cancel or timeout 取消或超时| F[Release 释放]
  E -->|Leave 离开| G[Release and award 释放与积分]
```

**Reusable packages / 复用模块:** matching, workflow, queue/gorm, HTTP callbacks.

## Run / 运行

From the repository root with Go 1.24+; SQLite examples require CGO and a C compiler.

启动后按下方 curl 查询房间、创建配对、模拟双方加入与离开；使用新会话 ID，30 秒内加入，重复离开不重复发积分。

```sh
go run ./examples/voice-room
go test -race ./examples/voice-room
```

## Expected behavior / 预期结果

Concurrent reservation, duplicate requests, cancellation, timeout and restart are covered by tests.

测试覆盖并发预留、重复请求、取消、超时与重启。

## Boundaries / 能力边界

Simulated media events; no actual audio transport.

模拟媒体事件，不包含真实音频传输。

## Detailed instructions / 详细使用说明

A runnable example of the voice room backend lifecycle. SQLite stores demo profiles, room occupancy, session state, points, and durable workflow checkpoints. The HTTP join endpoint simulates a voice provider reporting that a participant joined. The example uses local profiles and simulated media events.

```mermaid
flowchart TD
  A[Recommend rooms] --> B[Find a compatible partner]
  B --> C[Reserve two seats and enqueue the session]
  C --> D[Wait for join or cancellation]
  D -->|Both speakers joined| E[Open the session]
  D -->|Canceled or deadline reached| F[Release the seats]
  E -->|A participant leaves| G[Close, release seats, and grant points]
```

Room recommendation coarse-ranks by popularity and reranks with latency and free seats. The partner matcher checks language preferences and blocks in both directions, then favors the longest-waiting compatible speaker. Reserving the pair, reserving two seats, and enqueueing the workflow share one SQL transaction.

## Run the example

From the module root, start the API and worker. The SQLite driver requires CGO and a C compiler.

```sh
go run ./examples/voice-room
```

The server uses `127.0.0.1:8091` and creates `voice-room.db`. Set `VOICE_ROOM_DB` to use a different file. Speaker IDs are demo input provided by the caller.

In another terminal, recommend rooms for Lin, then request the `quiet` room. Use a fresh match ID for each new session. Reusing the same ID with the same room and requester returns the existing session.

```sh
base=http://127.0.0.1:8091
curl -fsS "$base/rooms?speaker=lin"
curl -fsS "$base/matches" -H 'Content-Type: application/json' \
  -d '{"id":"demo-1","room":"quiet","speaker":"lin"}'
```

On a fresh database the response pairs Lin with Riley. Submit both join events within 30 seconds. If you are reusing a database, read the pair from the response first.

```sh
for speaker in lin riley; do
  curl -fsS "$base/sessions/demo-1/join" -H 'Content-Type: application/json' \
    -d "{\"speaker\":\"$speaker\"}"
done
curl -fsS "$base/sessions/demo-1"
```

Check the status again if it is still `reserved`. Once it is `active`, either participant can leave. Leaving closes the session, releases seats, and grants each participant 10 points once.

```sh
curl -fsS "$base/sessions/demo-1/leave" -H 'Content-Type: application/json' \
  -d '{"speaker":"lin"}'
curl -fsS "$base/speakers/lin/points"
```

For a session awaiting joins, send the same speaker body to `POST /sessions/{id}/cancel` to cancel. You can also let the deadline pass to observe timeout. Both paths release the seats and return the pair to the waiting pool. Restart the example with the same database to resume any pending workflow.

Run the integration tests to exercise concurrent reservations, cancellation, timeout, restart after one speaker has joined, and duplicate requests.

```sh
go test -race ./examples/voice-room
```
