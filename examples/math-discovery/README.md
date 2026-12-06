# Mathematical discovery example (design draft)

Demonstrate StepHarbor orchestration on public, non-security mathematical benchmarks such as combinatorial identities and integer polynomial identities.

## Workflow

Plan → Generate → Deduplicate → Verify → Archive. Each run has a fixed iteration and time budget. Use existing StepHarbor lifecycle APIs rather than a new scheduler.

## Local deployment target

RTX 3060 6 GB; Ollama with a configurable 1.5–4B math model, one GPU request at a time. Deterministic verification on CPU. Optional scoring is advisory, never proof.

## Acceptance criteria

- Structured candidate identities with bounded integer coefficients and degrees.
- Exact coefficient comparison and reproducible counterexamples; no generated code execution.
- Report accepted, rejected, duplicate and inconclusive candidates separately.
- Compare baseline and feedback-enabled runs under equal budgets.
- Add Windows and Linux setup scripts and offline tests.

## Scope and status

This is a design-only draft. Implementation, integration tests and deployment scripts are not yet included. The benchmark excludes real cryptographic targets, keys and undisclosed cryptanalytic attacks. No claim of novel mathematical discoveries is made.
