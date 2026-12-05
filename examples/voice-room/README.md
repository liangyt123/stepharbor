# Voice room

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
