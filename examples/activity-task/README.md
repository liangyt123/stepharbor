# Activity points service

**Generated architecture:** From the repository root run `python3 scripts/generate-example-architecture.py --example activity-task`, then open this example's `architecture/architecture.html`. The website's example architecture index publishes the generated report; no hand-maintained diagram.

[简体中文](README.zh-CN.md)

Start a persistent local HTTP service. Startup initializes SQLite, the launch-week activity and Lin/Sam demo participants without submitting jobs. Progress and job admission are atomic; a qualifying participant earns 100 points once using the existing grouped SQL effect. Client-supplied progress is trusted demo input, not production activity tracking.

```sh
go run ./examples/activity-task
curl -fsS http://127.0.0.1:8093/activities/launch-week/progress -H 'Content-Type: application/json' -d '{"id":"p1","participant":"lin","completedActions":3}'
curl -fsS http://127.0.0.1:8093/progress/p1
curl -fsS http://127.0.0.1:8093/activities/launch-week/participants/lin/points
go test -v ./examples/activity-task
```

Set ACTIVITY_DB to choose a database. Identical progress retries reuse the original job; conflicting IDs return 409. Status is 202 until terminal. New progress IDs for the same participant do not grant duplicate awards. The API test drives real HTTP requests; original SQL load and backend tests remain unchanged. Loopback only; no real authentication or authoritative action tracking.
