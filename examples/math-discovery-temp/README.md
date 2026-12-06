# Math discovery clean-room prototype (temporary)

This is a side-by-side experiment, not a replacement for math-discovery.
It follows the framework-first skill and uses the same StepHarbor native
DAG, IterationPlan, Strategy, Beam, Interleave, Keys, Ollama and Lean
plugins. No new public framework APIs, worker, scheduler, or store.
The original application and its run IDs remain separate.

From the module root (Go 1.24+, CGO):

    go test ./examples/math-discovery-temp
    go run ./examples/math-discovery-temp -offline -topic "integer identities" -db /tmp/math-temp.db -id discovery-1
    go run ./examples/math-discovery-temp -offline -topic "integer identities" -db /tmp/math-temp.db -id discovery-1 -resume

For theorem search, provide a trusted human-reviewed single Lean proposition:

    printf '%s\n' '∀ x : ℤ, x + 0 = x' > /tmp/math-temp-theorem.txt
    go run ./examples/math-discovery-temp -offline -theorem-file /tmp/math-temp-theorem.txt -db /tmp/math-temp.db -id proof-1

Remove -offline and use an existing prepared Mathlib project and installed
MiniCPM5-2B model to run real inference and verification. No model download
is performed. The verifier uses fixed allowed tactic paths, the complete
proposition, standalone Lean and a transitive axiom allowlist. The
proposition filter is not a sandbox: theorem files must be trusted.
The topic mode accepts only bounded typed Nat/Int arithmetic expressions;
an exact witness may refute a conjecture before Lean. Not finding a witness
or a proof does not establish truth, falsity or novelty. Offline fixtures
cannot certify proofs.

## Parity gate (before replacement)

Baseline at f61d986: original 26 production Go files, 4,020 physical
lines (including blanks/comments); prototype 3 production Go files, 588
lines plus 74 test lines. This is a scope comparison, NOT an equivalent
functionality reduction. The old example is retained.

Implemented in the prototype:
- shared iterative theorem and typed arithmetic discovery execution;
- bounded candidates, rounds, paths, structural deduplication, beam
  frontier and exact Nat/Int counterexamples;
- model-selected fixed tactics, diagnostic feedback, Lean axiom check
  and source hash; independent IDs and SQLite resume;
- offline test fixtures and proof-boundary tests.

Still required before replacement:
- reviewed natural-language formalization, exploratory topic workflow;
- recursive conjunction/lemma decomposition and composition, auxiliary
  synthesis and reuse, Mathlib premise retrieval, actual continuation
  dependency receipts, richer pruning observations;
- persistent cross-run knowledge, optional Lean LSP, polynomial benchmark
  coverage/goal policy, optional embedding and ranking integrations;
- deployment scripts, external report checker, real Lean and model tests;
- parity against the original scenarios, including failure and restart,
  production LOC and API comparison. Do not delete the original until
  these requirements are met and replacement is approved.
