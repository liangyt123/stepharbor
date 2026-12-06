# Model training service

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

Run identity is separate from model identity. SubmitSQL commits the run record and workflow atomically. Identical retries reuse the existing job; conflicts return 409. GET returns 202 while pending and 200 for terminal state. Fixed simulator workers consume a bounded queue and acquire weighted permits before completing training. Callbacks resolve physical job identity through the durable run record; the workflow inspects the provider and validates its artifact rather than trusting callback data.

HTTP tests submit four runs and verify their results. Existing scenario tests retain deterministic resource overlap, duplicate callbacks and replay checks. The service uses a persistent SQL execution ledger and terminal notification intent. Completed synthetic executions are not repeated after restart; pending synthetic calculations may be recomputed, and callbacks are retried until acknowledged. Single-process fixture only: no actual GPU, distributed claim protocol or exactly-once external computation. Workflow timeout is not proof that external work has stopped.

Execution claims now carry an independent SQL fence and lease. The simulator explicitly opts into reclaiming expired repeatable work, with a 90-second lease covering its bounded one-minute synthetic calculation. Ordinary claims never replay expired running work. The memory budget remains process-local; this is not distributed GPU scheduling.
