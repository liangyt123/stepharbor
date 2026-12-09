# Self-CI: StepHarbor validates itself

**[View generated architecture online](https://liangyt123.github.io/stepharbor/architecture-self-ci.html)** · [All example architectures](https://liangyt123.github.io/stepharbor/architectures.html)

Regenerate locally from the repository root: `python3 scripts/generate-example-architecture.py --example self-ci`. Open the generated local file `architecture/architecture.html` in a browser. The online preview reflects the latest successfully deployed main build; local generation reflects your current checkout.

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

## Optional targeted code review

Default Self-CI and GitHub workflows run deterministic checks only, with zero
model requests. Ordinary application features, documentation and fixes with
adequate regression tests need no independent model review. After staging a
coherent change, an optional local risk plan examines paths, not source:

```sh
go run ./examples/self-ci --target review-plan --base HEAD
```

The JSON result reports immutable base/target tree identities, suggested roles
and model_requests=0. Empty suggestions are not proof of safety: security,
concurrency, transaction and durable-recovery risks still require targeted
inspection and appropriate tests/human review. The plan never invokes AI.

Only if a concrete residual risk warrants additional model assistance, and the
operator authorizes the provider and source disclosure, explicitly choose the
relevant role(s):

```sh
export STEPHARBOR_REVIEW_MODEL=your-installed-model
go run ./examples/self-ci --target review --base HEAD --roles reliability
```

Allowed roles: architecture,reliability,security,tests. Missing, unknown or
duplicate roles fail before model setup; all roles are never selected implicitly.
Set STEPHARBOR_REVIEW_ENDPOINT and STEPHARBOR_REVIEW_API_KEY only for an
authorized OpenAI-compatible provider. Review sends a bounded diff, inventory
and selected source excerpts to that endpoint. Review is not an approval gate.
Use actual base commit for branch review. Retain evidence locally and reuse it
when base, target, model configuration, role and risk are unchanged. The
tool exposes tree identities but does not maintain a cross-run model cache or
prevent deliberate duplicate invocation. Only rerun after material new risk
or changed evidence. The agent verifies findings with source and tests; zero
to three review-fix rounds is a ceiling, not a quota. No model-generated command
is executed. Normal PR human review and deterministic CI remain independent.
