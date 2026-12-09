# Model training service

**[View generated architecture online](https://liangyt123.github.io/stepharbor/architecture-model-training.html)** · [All example architectures](https://liangyt123.github.io/stepharbor/architectures.html)

Regenerate locally from the repository root: `python3 scripts/generate-example-architecture.py --example model-training`. Open the generated local file `architecture/architecture.html` in a browser. The online preview reflects the latest successfully deployed main build; local generation reflects your current checkout.

[简体中文](README.zh-CN.md)

Start a local persistent service with four seeded model configurations and an estimated 8 GiB resource budget. No training runs are submitted at startup. TRAINING_DIR selects the database and artifact directory.

```sh
go run ./examples/model-training
curl -fsS http://127.0.0.1:8096/models
curl -fsS http://127.0.0.1:8096/resources
curl -fsS http://127.0.0.1:8096/runs -H 'Content-Type: application/json' -d '{"id":"run-c","modelId":"c"}'
curl -fsS http://127.0.0.1:8096/runs/run-c
go test -v ./examples/model-training
```

Run identity is separate from model identity. Submit + gormqueue.Write commits the run record and workflow atomically. Identical retries reuse the existing job; conflicts return 409. GET returns 202 while pending and 200 for terminal state. Fixed executor workers claim bounded SQL work and acquire weighted permits before completing training. Callbacks resolve physical job identity through the durable run record; the workflow inspects the provider and validates its artifact rather than trusting callback data.

The in-memory simulator is test-only (`simulator_test.go`, `finish_test.go`). HTTP tests submit four runs and verify their results. Existing scenario tests retain deterministic resource overlap, duplicate callbacks and replay checks. The service uses a persistent SQL execution ledger and terminal notification intent. Completed synthetic executions are not repeated after restart; pending synthetic calculations may be recomputed, and callbacks are retried until acknowledged. No actual GPU or exactly-once external computation; SQL claims are fenced and resource admission is process-local. Workflow timeout is not proof that external work has stopped.

Execution claims now carry an independent SQL fence and lease. The durable synthetic provider explicitly opts into reclaiming expired repeatable work, with a renewable three-second lease. Ordinary claims never replay expired running work. The memory budget remains process-local; this is not distributed GPU scheduling.
