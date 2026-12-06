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

## Version 2 — proof search and knowledge

Use a new run ID for this version. Prior temp checkpoints are intentionally
unsupported. For a reviewed translation draft (no Lean execution):

    go run ./examples/math-discovery-temp -formalize-topic "费马大定理的初等证明"

Review the returned proposition and assumptions before putting a trusted
statement into a theorem file. For optional incremental diagnostics add
-lean-session. Successful results always use standalone Lean and the
axiom allowlist; LSP is only a diagnostic fast path.

Theorem mode supports recursive outer conjunctions, leaf verification and
a final independent composition node with explicit receipt dependencies.
Failed-state continuation edges carry actual predecessor receipts;
retrieved premise names are validated and may only be used from the
corresponding predecessor. History observations and beam selection use the
existing search plugin. A single optional typed auxiliary branch reserves
two checks, validates the lemma first and only uses it after verification.
Exact-statement recipe hints and verified typed arithmetic lemmas are
stored in the existing knowledge catalog, scoped by Lean environment.
They are advisory: every reused lemma or recipe is verified again.
Offline never certifies proofs.

## Parity gate (before replacement)

Baseline at f61d986: original 26 production Go files, 4,020 physical
lines (including blanks/comments); prototype 3 production Go files, 588
lines plus 74 test lines at v1. Version 2 has 1,281 production Go lines
in six files and 169 test lines. This is a scope comparison, NOT an equivalent
functionality reduction. The old example is retained.

Implemented in the prototype:
- shared iterative theorem and typed arithmetic discovery execution;
- bounded candidates, rounds, paths, structural deduplication, beam
  frontier and exact Nat/Int counterexamples;
- model-selected fixed tactics, diagnostic feedback, Lean axiom check
  and source hash; independent IDs and SQLite resume;
- offline test fixtures and proof-boundary tests.

Still required before replacement:
- exploratory topic workflow and polynomial benchmark coverage/goal policy;
- richer pruning metrics and relevance ranking for reusable lemmas;
- optional embedding and ranking integrations;
- deployment scripts, external report checker, real Lean and model tests;
- parity against the original scenarios, including failure and restart,
  production LOC and API comparison. Do not delete the original until
  these requirements are met and replacement is approved.

## Capability harvest (v2)

Reuse: IterationPlan candidate subgraphs and Final/Finish, search History/Beam/Interleave/Keys, knowledge Store, Lean Project/Session and typed Ollama generation. No new public APIs or plugins. Keep arithmetic grammar, goal decomposition, tactic rules, weighted proof costs and proof receipt semantics local because they express this application's domain. Lean premise and axiom parsing overlap with the old example; defer consolidation until the side-by-side comparison passes rather than introduce an extra abstraction or change the baseline. Generic transport, persistence and scheduling remain framework-owned. Full repository and real Lean tests are still required.
