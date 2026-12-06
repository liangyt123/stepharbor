# Automated testing service

[简体中文](README.zh-CN.md)

Start a local persistent test platform. Startup seeds four suite definitions (standard, transient, regression, outage), not test runs. AUTOTEST_DIR selects the workflow database and evidence directory.

```sh
go run ./examples/automated-testing
curl -fsS http://127.0.0.1:8095/suites
curl -fsS http://127.0.0.1:8095/runs -H 'Content-Type: application/json' -d '{"id":"release-1","suite":"standard","revision":"commit-001"}'
curl -fsS http://127.0.0.1:8095/runs/release-1
go test -v ./examples/automated-testing
```

Submit a new run ID for another revision. Identical retries return 202; conflicting identity returns 409. GET returns 202 for pending, 200 for terminal, with the release gate and evidence report when completed. Standard runs 14 checks; transient runs 15 including one infrastructure retry; regression and outage block downstream stages. Suite definitions and revision are persisted at admission via SubmitSQL.

The existing Search runtime handles stage progression, bounded retries and joins. The runner checks integer parsing over loopback HTTP, not actual CI commands. Its execution ledger remains in memory; workflow and artifacts persist, but remote exactly-once recovery across process crashes is not guaranteed. No real deployment, authentication or arbitrary command execution. Existing backend tests remain.
