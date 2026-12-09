# Automated testing service

**[View generated architecture online](https://liangyt123.github.io/stepharbor/architecture-automated-testing.html)** · [All example architectures](https://liangyt123.github.io/stepharbor/architectures.html)

Regenerate locally from the repository root: `python3 scripts/generate-example-architecture.py --example automated-testing`. Open the generated local file `architecture/architecture.html` in a browser. The online preview reflects the latest successfully deployed main build; local generation reflects your current checkout.

[简体中文](README.zh-CN.md)

Start a local persistent test platform. Startup seeds four suite definitions (standard, transient, regression, outage), not test runs. AUTOTEST_DIR selects the workflow database and evidence directory.

```sh
go run ./examples/automated-testing
curl -fsS http://127.0.0.1:8095/suites
curl -fsS http://127.0.0.1:8095/runs -H 'Content-Type: application/json' -d '{"id":"release-1","suite":"standard","revision":"commit-001"}'
curl -fsS http://127.0.0.1:8095/runs/release-1
go test -v ./examples/automated-testing
```

Submit a new run ID for another revision. Identical retries return 202; conflicting identity returns 409. GET returns 202 for pending, 200 for terminal, with the release gate and evidence report when completed. Standard runs 14 checks; transient runs 15 including one infrastructure retry; regression and outage block downstream stages. Suite definitions and revision are persisted at admission via Submit + gormqueue.Write.

The HTTP service uses DAG dependencies for stage progression and release gates; the earlier Search path remains in `strategy_test.go` and scenario tests. The runner checks integer parsing over loopback HTTP, not actual CI commands. Its execution ledger remains in memory; workflow and artifacts persist, but remote exactly-once recovery across process crashes is not guaranteed. No real deployment, authentication or arbitrary command execution. Existing backend tests remain.

### DAG execution

The HTTP service uses native DAG dependencies for test cases, retry eligibility and release gates. Optional retry nodes skip execution unless the first attempt returned confirmed infrastructure failure and the stage permits retry. A failed gate blocks downstream tests. The HTTP report still counts actual attempts (14/15 for standard/transient), not placeholder nodes. Submission persists the exact suite snapshot atomically with the graph. The earlier Search scenarios remain as regression tests. Use a fresh AUTOTEST_DIR for this example version; old Search-backed run records are not automatically migrated.
