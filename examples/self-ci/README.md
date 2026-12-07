# Self-CI: StepHarbor validates itself

[简体中文](README.zh-CN.md)

Run from the module root with Go 1.25+, CGO and a C compiler:

```sh
go run ./examples/self-ci --target go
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

Expected successful summary: three passed checks and SELF_CI gate=APPROVED. The workflow uploads command logs and the SQLite database from the temporary artifact directory. Commands are fixed in source and invoked without a shell. Test assertion failures are terminal verdicts, not automatically retried as infrastructure failures. Re-execution of a command after an interrupted commit remains possible; this example does not demonstrate cross-run recovery or exactly-once subprocess execution. The GitHub runner remains the external execution environment. Existing full CI, race, backend matrix, performance and Pages workflows remain independent; the Go check gate does not itself authorize deployment; Website uses the separate target below.

[Actual workflow](../../.github/workflows/self-ci.yml)

Child workers use a 3 minute 10 second execution timeout, a 4 minute lease and one automatic attempt per check; subprocesses have their own 3 minute deadline.

## Website quality validation

Python 3, Node.js 22 and Playwright Chromium are required (Ubuntu / WSL dependency installation):

```sh
npm install --prefix /tmp/stepharbor-website-browser --no-audit --no-fund playwright@1.58.2
/tmp/stepharbor-website-browser/node_modules/.bin/playwright install --with-deps chromium
NODE_PATH=/tmp/stepharbor-website-browser/node_modules go run ./examples/self-ci --target website
```

The same RunSearch plan generates four fixed checks: static HTML/link/JS validation, desktop 1280px, mobile 390px and mobile 320px. Two child workers schedule real checks; each browser check reuses the local preview handler on its own ephemeral port and validates the plugin catalog, bilingual examples, interactive states and layout. No model API, external service or public preview is needed.

The [Website workflow](../../.github/workflows/website.yml) installs tools and uploads artifacts. Only main may publish Pages, and only after the entire website Self-CI gate passes. Missing, unsuccessful or timed-out checks block publication. Logs and the SQLite database remain in the printed temporary artifact directory. This is a fixed matrix, not a dynamic DAG or an automatic source-editing agent; it does not guarantee exactly-once subprocess execution or cross-run recovery.

## Autonomous code review

Run one independent, read-only review pass over the staged tree (or the checked-out branch against its base):

```sh
# Local OpenAI-compatible Ollama endpoint; use an installed model with sufficient context.
export STEPHARBOR_REVIEW_MODEL=your-installed-model
go run ./examples/self-ci --target review --base HEAD
```

For another explicitly authorized OpenAI-compatible provider set STEPHARBOR_REVIEW_ENDPOINT (the complete chat-completions URL) and STEPHARBOR_REVIEW_API_KEY as needed. This opt-in mode sends the selected repository diff, inventory, policy and source excerpts to the configured endpoint. It is not enabled by the default CI workflow. Never configure an unauthorized provider for private source. Model credentials remain in the process configuration, not durable job inputs.

The same RunSearch matrix runs independent framework-maintainer, reliability, security/correctness and test roles. Each selects real changed source and relevant existing code; findings must cite observed source lines. Context and excerpts are bounded; incomplete inspection is not a successful pass. The role JSON artifacts contain suggestions, not verified defects. SELF_CI review=COMPLETED indicates role completion, including when findings exist. It is not an approval of the code. An empty report does not establish correctness.

The development agent independently validates every finding, ignores false positives with a reason, fixes confirmed defects and reruns actual tests and review of the corrected staged tree. At most three review-fix rounds per task; stop early when resolved, otherwise report unresolved issues in the PR. Self-CI runs one pass; the agent owns the bounded editing loop. No model-generated command is executed, no additional human approval is requested during development, and the normal PR stage is the human review boundary. Without an authorized model the agent reviews directly. Existing deterministic CI checks remain independent.
