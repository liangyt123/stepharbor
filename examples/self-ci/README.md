# Self-CI: StepHarbor validates itself

[简体中文](README.zh-CN.md)

Run from the module root with Go 1.24+, CGO and a C compiler:

```sh
go run ./examples/self-ci
```

This is a real engineering workload, not the synthetic remote runner in automated-testing. GitHub Actions supplies the checkout, Go toolchain, runner and artifact upload. StepHarbor owns the internal durable task matrix: RunSearch generates three allowlisted command jobs, two child workers execute actual Go commands, SQLite persists the checkpoints and join receipts, and the parent joins all results. Any nonzero exit, missing result, failed/cancelled child or timeout blocks the local gate.

| Check | Real command |
|---|---|
| vet | go vet ./... |
| core-tests | go test -short -count=1 -timeout=2m ./src/workflow ./src/search ./src/orchestration |
| api-tests | go test -short -count=1 -timeout=2m . |

```mermaid
flowchart TD
  A[GitHub Actions runner] --> B[StepHarbor RunSearch]
  B --> C[go vet]
  B --> D[Core tests]
  B --> E[Application API tests]
  C --> F[Durable join receipts]
  D --> F
  E --> F
  F --> G{All checks passed?}
  G -->|Yes| H[Gate approved]
  G -->|No| I[Nonzero exit]
```

Expected successful summary: three passed checks and SELF_CI gate=APPROVED. The workflow uploads command logs and the SQLite database from the temporary artifact directory. Commands are fixed in source and invoked without a shell. Test assertion failures are terminal verdicts, not automatically retried as infrastructure failures. Re-execution of a command after an interrupted commit remains possible; this example does not demonstrate cross-run recovery or exactly-once subprocess execution. The GitHub runner remains the external execution environment. Existing full CI, race, backend matrix, performance and Pages workflows remain independent; this extra gate does not itself authorize deployment.

[Actual workflow](../../.github/workflows/self-ci.yml)

Child workers use a 3 minute 10 second execution timeout, a 4 minute lease and one automatic attempt per check; subprocesses have their own 3 minute deadline.
