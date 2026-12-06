# Mathematical discovery example

A deliberately bounded mathematical verification benchmark using StepHarbor durable workflows and a local Ollama model. It evaluates integer polynomial identities, not cryptographic security.

## Run from the repository root

Requires Go 1.24+, CGO and a C compiler for SQLite. Install Ollama separately and start its local server before running online mode.

Windows: `powershell -File examples/math-discovery/scripts/setup.ps1`

Linux: `sh examples/math-discovery/scripts/setup.sh`

Then:

```sh
go run ./examples/math-discovery -model phi4-mini-reasoning -id math-local-001
go run ./examples/math-discovery -offline -id math-offline-001
go test ./examples/math-discovery
```

For a 6 GB GPU configure the Ollama **server** with OLLAMA_NUM_PARALLEL=1 and OLLAMA_MAX_LOADED_MODELS=1 before starting it. The client requests a 2048-token context and at most 1024 generated tokens. Actual GPU usage depends on the installed model and server.

## Workflow

Generate → Verify. StepHarbor Flow and RunFlow own durable execution; SQLite stores checkpoints. The model returns at most eight structured pairs of coefficient arrays. Exact comparison verifies equality over integers; symmetric pairs and trailing zeros are normalized for deduplication within one run. The output contains accepted, rejected, duplicate and invalid counts. The model cannot submit executable code. Offline mode supplies two fixed test candidates.

Use a fresh workflow ID for each independent experiment; retain the database and ID when inspecting an existing run. A run has a two-minute context deadline.

## Limitations

The initial implementation is a single-round benchmark, not an autonomous discovery system. Equal coefficient vectors do not establish novelty. Multi-round memory, retrieval, formal proof, model-based ranking and equal-budget experiments remain future work. No claims about actual cryptographic weaknesses are made. GPU usage and end-to-end online behavior require local validation.
