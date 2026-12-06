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

## Version 3 — exploration and polynomial coverage

All dynamic mathematical research modes use the same IterationPlan, State,
candidate admission and receipts. For a fixed polynomial benchmark or six
coverage goals (constant/linear/higher, equal/unequal):

    sh examples/math-discovery-temp/scripts/run.sh -offline -benchmark coverage -id coverage-v3 -db /tmp/math-v3.db -rounds 3 -budget 9 > /tmp/coverage.json
    python3 examples/math-discovery-temp/tools/check_report.py /tmp/coverage.json

Use -benchmark fixed for bounded exploration without early coverage convergence.
Coefficients are normalized and independently compared exactly. Unequal
polynomials include an integer witness; optional -polynomial-lean uses an
existing prepared Mathlib project for standalone certification. No Lean
project is needed for the exact-only benchmark.

For natural language exploration:

    sh examples/math-discovery-temp/scripts/run.sh -offline -explore-topic "Fermat's last theorem" -id explore-v3 -db /tmp/math-v3.db -rounds 2 > /tmp/explore.json
    python3 examples/math-discovery-temp/tools/check_report.py /tmp/explore.json

This uses RoundNodes with plan, background/approach/experiment, and review
phases and cross-round feedback. Power equation experiments are evaluated
exactly; all prose remains unverified. Remove -offline for the installed
Ollama model. Use the existing original bootstrap setup for dependencies;
the temp run script deliberately never downloads a model or starts services.
Resume with identical flags and -resume; use new IDs for version 3.

The independent checker checks report hashes, graph dependencies, typed
arithmetic witnesses, polynomial comparisons and coverage. It shares pure
Python math checks with the original report checker. It does not replay Lean
or certify proof semantics. CI runs both offline modes, checks reports and
compares resumed outputs.

## Version 4 — ranking, optional decisions and deployment

The same installed Ollama model can rank admitted polynomial candidates with
-rank. It must return a complete permutation; bad output falls back to rules.
Optional -jev-url accepts a prepared JevAny base URL for choosing an uncovered
coverage target and a bounded width. Low confidence or service failure falls
back to the original coverage rules. Neither advisory decision changes exact
comparison or proof semantics. The report records both sources. Use fresh run
IDs for v4.

The shared deployment launcher works from any directory (Python 3):

    python3 examples/math-discovery-temp/scripts/deploy.py coverage local-v4 --offline
    python3 examples/math-discovery-temp/scripts/deploy.py coverage local-v4 --offline --resume
    python3 examples/math-discovery-temp/scripts/deploy.py draft draft-v4 --topic "integer identities"

For online runs omit --offline. Add --rank for same-model ordering; --jev
requires an already-running optional service. The launcher reuses the original
Ollama/Lean/WSL preparation, uses the existing selected model, never pulls an
embedding model and only prepares Lean where needed. Outputs and SQLite state
are in the temp results directory. It checks a temporary report before atomic
publication; a failed check preserves the previous report. A draft proposition
is never overwritten if edited and must be reviewed before proof mode.
For example, after reviewing a draft:

    python3 examples/math-discovery-temp/scripts/deploy.py proof proof-v4 --theorem-file examples/math-discovery-temp/results/draft-v4.theorem.txt

Optional vector retrieval remains pending. No real Ollama, Lean or JevAny
service run is claimed by the fixture tests.

## Version 5 — optional backends and proof pruning observations

All theorem planning runs now include the 13 pruning counters in
State.Pruning: duplicate paths, eligible/exhausted/deferred/selected parents,
repeated/stagnant/cyclic displays, deferred/offered/selected options, peak
beam width and planning calls. Paths are checked by both recipe and rendered
code, and exhausted parents are excluded. Display observations change priority
and width, not proof semantics. Counters aggregate actual calls, not unique
global states; SelectedOptions counts ordinary offered proof paths (auxiliary
checks consume the separate weighted verification budget). The report checker
enforces parent accounting and width bounds. Use fresh IDs for v5.

Optional polynomial vector memory:

    python3 examples/math-discovery-temp/scripts/deploy.py coverage vector-v5 --vector-memory
    python3 examples/math-discovery-temp/scripts/deploy.py coverage vector-v5-next --vector-memory

Requires an already installed nomic-embed-text (768 dimensions) and Qdrant.
The launcher reuses the existing preparation and never pulls an embedding
model. It uses an isolated collection math_discovery_temp_nomic_v1. The
eight nearest typed examples are independently recalculated and deduplicated,
snapshot into the DAG seed, and included as advisory model feedback only.
They do not count toward new evidence or coverage. Publishing uses stable
IDs and acknowledged upsert after the graph completes. Resume reuses the
original snapshot and can retry idempotent publication. Explicitly requested
memory errors are surfaced, not silently hidden.

Optional LeanCopilot polynomial certification:

    python3 examples/math-discovery-temp/scripts/deploy.py coverage copilot-v5 --lean-copilot

Requires the separately prepared original lean-copilot Lake project; the
launcher does not prepare or download Copilot weights implicitly. The
ordinary model and ordinary Mathlib mode remain unchanged. Copilot uses
the fixed search_proof tactic on the exact same proposition, standalone Lean
and the same transitive axiom allowlist. A failed search preserves its
receipt and falls back to deterministic Mathlib proof construction in that
project. Successful search and fallback each identify their actual source
and hash. Exact polynomial truth is separate from formal proof status.
No model-emitted Lean source is executed.

For direct Go runs, use -vector-url with the configured Qdrant URL,
or -lean-copilot -lean-project with the prepared Copilot project.
Both options are online benchmark-only; they are disabled by default.
The tests exercise protocol, snapshot, publication, fallback and counters
using HTTP and process fixtures, not actual model inference.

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
- relevance-ranking parity for reusable lemmas and real backend validation of optional vector memory/Copilot;
- real Lean and model tests;
- parity against the original scenarios, including failure and restart,
  production LOC and API comparison. Do not delete the original until
  these requirements are met and replacement is approved.

## Capability harvest (v2)

Reuse: IterationPlan candidate subgraphs and Final/Finish, search History/Beam/Interleave/Keys, knowledge Store, Lean Project/Session and typed Ollama generation. No new public APIs or plugins. Keep arithmetic grammar, goal decomposition, tactic rules, weighted proof costs and proof receipt semantics local because they express this application's domain. Lean premise and axiom parsing overlap with the old example; defer consolidation until the side-by-side comparison passes rather than introduce an extra abstraction or change the baseline. Generic transport, persistence and scheduling remain framework-owned. Full repository and real Lean tests are still required.

## Capability harvest (v3)

Reuse: the existing IterationPlan serves polynomial coverage/fixed search; RoundNodes and RunGraph serve exploration. A single typed model request configuration is shared by theorem, polynomial, exploration and formalization calls. The old and temp report checkers share the independent math checks in tools/math_report_checks.py rather than duplicate their arithmetic evaluator. Keep polynomial representation, exact comparison, coverage goals and power equations local: they are mathematical benchmark domain rules. No new framework public APIs, plugins, storage or scheduler. Pending: optional external JevAny and embedding/retrieval adapters, ranking parity and richer proof statistics; no replacement until parity tests pass. Version 3 production Go LOC: 1,672 (9 files); tests: 264 lines. Scope remains less than the complete original.

## Capability harvest (v4)

Reuse: same Ollama typed JSON generation and Keys for bounded permutations; httpkit.JSONClient for JevAny; original bootstrap dependency preparation for deployment. Keep target choices, width policy, exact arithmetic, and prompt semantics local. The deployment entry shares service preparation but currently depends on the original example layout; move the shared launcher during replacement. No new public framework APIs or plugins. The duplicated report publication flow is a small candidate for consolidation when the original launcher is removed, rather than adding an extra permanent wrapper. Production Go LOC: 1,795 (10 files). Vector retrieval and real backend verification remain outstanding.

## Real backend acceptance (required before replacement)

Run on the machine with the installed MiniCPM5-2B model and prepared Mathlib:

    python3 examples/math-discovery-temp/scripts/verify_real.py --output examples/math-discovery-temp/results/real-v4-001

The output directory must be new. By default no model or dependency is downloaded; optionally add `--prepare` to reuse the existing bootstrap for the selected primary model and Mathlib. It never requests an embedding or LeanCopilot model. The gate requires real Ollama formalization, trusted conjunction proof/composition, rejection of a false theorem, actual model-generated arithmetic candidates certified by Lean, independent standalone replay with the axiom allowlist, and exact resume equality. A human-reviewed fixture is used for the theorem, not the model's draft. All reports, replay sources/logs and `acceptance.json` remain in the output directory; only exit 0 plus status passed counts as success. A missing backend, failed inference, unproved positive test, or failed replay returns nonzero. CI tests the harness logic without claiming a real service run. No real service is installed or executed merely by committing this gate.

Capability harvest: reuse deploy.publish, report checks, existing bootstrap and the application's Lean/Ollama adapters. The independent replay is intentionally outside the application and does not introduce a second production execution path. The default gate does not exercise optional vector memory or LeanCopilot. Version 5 implements them; run the explicit optional commands above against prepared services and independently replay formal receipts before claiming full parity. Keep the original until real parity is satisfied.

## Capability harvest (v5)

The original Qdrant/Ollama transport logic was domain-independent. Rather than copying it, temp uses the new typed retrieval.VectorStore and EmbedOllama adapter; HTTPKit's CallJSONMethod shares the existing transport/resource/response-limit implementation for GET/PUT/POST instead of a second client. The adapter is in the existing retrieval plugin (no new plugin). The original example is retained as a baseline, including its old adapter until replacement. Actual adoption by temp and independent protocol tests are included. Copilot proof selection and pruning counters stay local: they express proof-specific receipt and scoring semantics, while existing Lean Project, search History/Beam/Interleave and Keys supply generic execution and selection. No extra scheduler, database or compatibility layer. The application and shared Go production code increase for the newly restored capabilities; assess total LOC at replacement.
