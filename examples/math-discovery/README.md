# Mathematical discovery example

A bounded public mathematical verification benchmark using StepHarbor durable workflows and local Ollama inference. It evaluates integer polynomial identities, not cryptographic security.

## Requirements and launch

Go 1.24+, CGO and a C compiler for SQLite. Offline mode requires no Ollama. Install Ollama separately for online mode and start its local server.

Windows: `powershell -File examples/math-discovery/scripts/setup.ps1`

Linux: `sh examples/math-discovery/scripts/setup.sh`

Run from repository root:

```sh
go test ./examples/math-discovery
go run ./examples/math-discovery -offline -rounds 3 -id offline-001
go run ./examples/math-discovery -model phi4-mini-reasoning -rounds 8 -timeout 20m -id local-001
```

For a 6 GB GPU set OLLAMA_NUM_PARALLEL=1 and OLLAMA_MAX_LOADED_MODELS=1 in the Ollama server environment before starting the server. The client requests a 2048-token context and at most 1024 generated tokens. Actual GPU usage depends on the installed model and server.

## Flags

| Flag | Default | Meaning |
| --- | --- | --- |
| -model | phi4-mini-reasoning | Local model |
| -db | math-discovery.db | SQLite workflow storage |
| -id | math-demo-002 | Logical run ID |
| -rounds | 3 | 1–32 generate/verify rounds |
| -timeout | 10m | Context deadline |
| -offline | false | Deterministic fixtures |
| -feedback | true | Include curated references and prior round counts in prompt |

Use fresh IDs for independent runs. Do not assume reusing an ID resumes a run: the underlying submission API rejects duplicate IDs. Durable state is retained in SQLite; the CLI does not yet provide an explicit resume command. Cancellation of the CLI wait is not equivalent to durable cancellation.

## Workflow and output

Each round has two declared durable stages: Generate → Verify. The model returns at most eight structured pairs of coefficient arrays. Exact comparison verifies equality over integers; symmetric pairs and trailing zeros are normalized for deduplication across rounds in the same workflow. No model-generated code is executed.

The JSON report contains model settings, cumulative counts, round count, unique candidate count, per-round History and Evidence. Evidence includes a normalized key for valid candidates and the first differing coefficient for rejected identities. In three-round offline mode the expected totals are 1 accepted, 3 rejected, 2 duplicates and 0 invalid. Offline fixtures are deterministic and do not demonstrate learning.

## Limitations

Equal coefficient vectors do not establish novelty. Feedback includes counts and up to three references from a five-entry curated public polynomial corpus. Shared memory across independent runs, formal proof and model-based ranking are not yet implemented. This example does not investigate real cryptographic systems or reproduce undisclosed attacks. Online inference and GPU usage require local validation.
