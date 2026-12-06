#!/usr/bin/env bash
set -euo pipefail

demo="${1:?example name required}"
root="$(pwd)"
dir="$(mktemp -d)"
pid=""
cleanup() {
  if [[ -n "$pid" ]]; then
    kill -TERM "$pid" 2>/dev/null || true
    wait "$pid" 2>/dev/null || true
  fi
  if [[ -f "$dir/server.log" ]]; then cat "$dir/server.log"; fi
  rm -rf "$dir"
}
trap cleanup EXIT
go build -o "$dir/demo" "$root/examples/$demo"
cd "$dir"
retry() {
  local n
  for n in $(seq 1 150); do
    if "$@"; then return 0; fi
    if ! kill -0 "$pid" 2>/dev/null; then return 1; fi
    sleep 0.2
  done
  return 1
}
start() {
  "$dir/demo" "$@" >server.log 2>&1 &
  pid=$!
}
stop() {
  kill -TERM "$pid"
  wait "$pid"
  pid=""
}
case "$demo" in
  agent-harness)
    export AGENT_DB="$dir/agent.db"
    start serve
    retry "$dir/demo" enqueue demo-1 "Research Go scheduling"
    retry grep -q 'approval requested: id=demo-1 key=' server.log
    key="$(sed -n 's/.*approval requested: id=demo-1 key=\([^ ]*\).*/\1/p' server.log | head -n1)"
    test -n "$key"
    stop
    start serve
    "$dir/demo" approve demo-1 "$key" yes
    agent_done() {
      "$dir/demo" result demo-1 > result.json 2>/dev/null && jq -e '.Status == "completed" and (.History | length == 2)' result.json >/dev/null
    }
    retry agent_done
    cat result.json
    ;;
  durable-review)
    # Initialize the schema before starting the worker process; otherwise
    # concurrent SQLite migrations can race on the first table creation.
    "$dir/demo" enqueue review-1
    start serve
    retry grep -q 'review requested for review-1, callback key ' server.log
    key="$(sed -n 's/.*review requested for review-1, callback key //p' server.log | head -n1)"
    test -n "$key"
    stop
    start serve
    callback() {
      curl -fsS --max-time 2 -H 'X-Callback-Token: local-demo' -H 'Content-Type: application/json' -d "$(jq -nc --arg key "$key" '{job_id:"review-1",key:$key,payload:{approved:true}}')" http://127.0.0.1:8090/callback
    }
    retry callback
    review_done() {
      "$dir/demo" result review-1 2>/dev/null | grep -Fx approved
    }
    retry review_done
    ;;
  postmatch)
    export POSTMATCH_DEMO=1 DEMO_DB="$dir/postmatch.db"
    start
    retry curl -fsS --max-time 1 -o /dev/null http://127.0.0.1:8080/workflow
    for outcome in completed rejected; do
      text="I am learning Go"
      if [[ "$outcome" == rejected ]]; then text="[reject]"; fi
      id="$(curl -fsS --max-time 3 http://127.0.0.1:8080/v1/posts -H 'Authorization: Bearer demo-user' -H "Idempotency-Key: $outcome" -H 'Content-Type: application/json' -d "$(jq -nc --arg text "$text" '{text:$text}')" | jq -er .id)"
      post_done() {
        curl -fsS --max-time 2 http://127.0.0.1:8080/v1/posts/"$id" -H 'Authorization: Bearer demo-user' | jq -e --arg status "$outcome" '.status == $status' >/dev/null
      }
      retry post_done
    done
    ;;
  voice-room)
    export VOICE_ROOM_DB="$dir/voice-room.db"
    start
    base=http://127.0.0.1:8091
    retry curl -fsS --max-time 1 -o /dev/null "$base/rooms?speaker=lin"
    curl -fsS --max-time 3 "$base/matches" -H 'Content-Type: application/json' -d '{"id":"demo-1","room":"quiet","speaker":"lin"}'
    for speaker in lin riley; do
      curl -fsS --max-time 3 "$base/sessions/demo-1/join" -H 'Content-Type: application/json' -d "$(jq -nc --arg speaker "$speaker" '{speaker:$speaker}')"
    done
    session_active() {
      curl -fsS --max-time 2 "$base/sessions/demo-1" | jq -e '(.Status // .status) == "active"' >/dev/null
    }
    retry session_active
    curl -fsS --max-time 3 "$base/sessions/demo-1/leave" -H 'Content-Type: application/json' -d '{"speaker":"lin"}'
    points_awarded() {
      curl -fsS --max-time 2 "$base/speakers/lin/points" | jq -e '.points == 10' >/dev/null
    }
    retry points_awarded
    ;;
  *) echo "Unknown service: $demo" >&2; exit 1 ;;
esac
stop
echo "SERVICE_SMOKE $demo passed"
