# Math discovery

The single StepHarbor mathematical research example uses the native DAG, IterationPlan, Strategy, Beam, History, Ollama and Lean plugins. It replaces the previous implementation with the v5 prototype. See [中文说明](README.zh-CN.md).

## Source-derived architecture and workflow inspection

From the repository root, generate a focused view before changing the example's orchestration:

```sh
go run ./tools/architecture-audit -root . -focus examples/math-discovery -max-workflow-nodes 24 -output ./stepharbor-reports/math-discovery
```

This writes a compact package-layer overview, a bounded source call-flow diagram grouped by Go file, a Markdown explanation and full JSON evidence. It is re-derived from the selected Go build each time; no runtime monitoring is enabled. The call-flow is a static navigation map, not the actual business DAG or a guarantee of runtime order. Model- or input-dependent topology is not knowable from source alone.

### How to read the Math Discovery shape

This example contains several different orchestration styles and should not be flattened into one enormous diagram:

- Exploration seeds a bounded stage graph with `RoundNodes`; model responses provide typed proposal/evidence data, not arbitrary generated Go code or an unconstrained DAG.
- Research and proof use bounded iterative candidate generation, verification and persisted graph execution. The frontier, beam/pruning policy and proof receipts are separate concerns.
- The external `math-research` MCP path lets an external agent create a graph, append evidence-driven nodes and seal it. That is a different topology owner from the local autonomous planner.
- Lean, SageMath, embeddings/vector memory, ranking and model providers are optional capability integrations with their own resource limits and verification boundaries.

The resulting graph can look busy because it combines exploration, theorem search, proof/refutation, service transport and optional backends. That complexity is partly real domain breadth, not automatically accidental coupling. Prefer a per-mode view. Review optimization candidates when the audit points to a long/high-complexity dispatcher, excessive cross-file fan-out, repeated orchestration mechanisms, or unresolved dynamic dispatch. A sensible refactoring order is to keep CLI/service wiring separate from domain orchestration, keep model proposal separate from deterministic validation/admission, and keep proof/evidence verification separate from candidate generation. Do not split files or packages solely to reduce diagram size, and do not merge stages whose retry, persistence or proof semantics differ.

## Run

From the repository root (Go 1.25+, CGO, Python 3):

```sh
go test ./examples/math-discovery
python3 examples/math-discovery/scripts/deploy.py coverage math-001 --offline
python3 examples/math-discovery/scripts/deploy.py coverage math-001 --offline --resume
python3 examples/math-discovery/scripts/deploy.py explore explore-001 --offline --topic "integer powers"
python3 examples/math-discovery/scripts/deploy.py discover discover-001 --offline --topic "integer identities"
```

Remove --offline for real inference using the selected installed Ollama model (default openbmb/minicpm5-2b). Setup can prepare the primary model and pinned Lean project; extra embedding and Copilot model downloads are not implicit.

```sh
python3 examples/math-discovery/scripts/deploy.py draft draft-001 --topic "integer identities"
# Review the draft and assumptions before using a trusted theorem file:
python3 examples/math-discovery/scripts/deploy.py proof proof-001 --theorem-file examples/math-discovery/results/draft-001.theorem.txt
python3 examples/math-discovery/scripts/deploy.py coverage rank-001 --rank
python3 examples/math-discovery/scripts/deploy.py coverage lean-001 --polynomial-lean
python3 examples/math-discovery/scripts/deploy.py coverage vector-001 --vector-memory
python3 examples/math-discovery/scripts/deploy.py coverage copilot-001 --lean-copilot
```

The vector option requires installed nomic-embed-text and Qdrant; Copilot requires its separately prepared Lake project. Optional JevAny uses --jev for coverage. Use --lean-session for diagnostic acceleration on discover/proof. The direct entry point is scripts/run.sh (or run.ps1) with Go flags; run with -help for options. The deployment entry validates reports before atomic publication. Use new run IDs and the new research-v5.db: previous checkpoints and report schemas are not supported. Existing vector collection identity remains unchanged.

## Verification boundaries

Offline fixtures never certify proofs. Exact bounded counterexamples and polynomial comparisons are separate from formal proof receipts. Trusted theorem files require human review; the proposition filter is not a sandbox. Standalone Lean and transitive axiom allowlists are required for certification, including Copilot. Failure to find a witness or proof does not establish truth, falsity or novelty. The report checker verifies exact evidence and structure, not Lean semantics.

```sh
python3 -m unittest discover -s examples/math-discovery/scripts -p 'test_*.py'
python3 examples/math-discovery/scripts/verify_real.py --output examples/math-discovery/results/real-v5-001
```

Real Ollama/Lean acceptance, optional vector/Copilot service verification, relevance ranking parity and original scenario parity are still outstanding at replacement. Replacement is explicitly approved before those gates; do not describe it as validated feature parity. The acceptance command requires a new output directory and may use --prepare for the primary model and Mathlib only.

## Unified research and live progress

```sh
python3 examples/math-discovery/scripts/deploy.py research study-001 --topic "integer power identities" --rounds 8 --budget 24 --lean-session
```

Research runs exploration, bounded arithmetic discovery (Lean checks), then a
formalization draft. Each stage has its own checked JSON report and persistent
DAG ID. The final manifest lists stage reports; human review is still required
before proving a drafted Lean proposition. Offline runs omit the draft.
Run IDs must be new; a failed stage can be inspected independently.

Use `--model`, `--plan-model`, `--review-model`, `--draft-model` to select
different installed Ollama models. Unspecified roles use the primary model;
additional role models are never downloaded implicitly. Execution uses three DAG workers by default. Logs on stderr include stage, node, model, correction
attempt, graph terminal counts every five seconds, and elapsed time. JSON on
stdout remains machine-readable. `--quiet` disables Go progress.
Enable the prepared optional services in actual topic research:

```sh
python3 examples/math-discovery/scripts/deploy.py research study-003 --topic "integer powers" --rounds 8 --budget 24 --lean-session --lean-copilot --jev --vector-memory
```

These options are passed to the discovery stage (not unrelated benchmarks).
JevAny selects a bounded direction and candidate width per round; invalid
decisions fall back to the deterministic policy. Arithmetic vector memory
loads a checked snapshot from a separate Qdrant collection at run start and
publishes locally recomputed finite checks at run end. Prior checks are
advisory, never proof claims. LeanCopilot is attempted for typed candidates
without finite counterexamples, with ordinary Lean as fallback. Additional
models/services must already be prepared. The free-text exploration and
human-reviewed draft stages remain unchanged. Real service acceptance is
separate from the mock integration tests.

### Bounded heterogeneous parallelism

`--workers 3 --gpu-parallel 1 --lean-parallel 2` is the conservative default.
Independent exploration roles and candidate branches are eligible concurrently.
The existing scheduler's fixed lanes bound Ollama, embeddings and LeanCopilot
together (GPU), independent Lean subprocesses plus diagnostic operations
(Lean), the mutable Lean session (one at a time), and JevAny (one at a time).
This is process-local admission, not automatic GPU-memory measurement.
Ollama already running keeps its server configuration; its own parallelism may
be lower than the client limit. Copilot-enabled discovery requests unload the
Ollama model when idle to reduce resident memory pressure. Dependencies, stage
boundaries and per-round candidate budgets are unchanged. A new parallel run
uses a distinct binding identity; use the same worker count when resuming,
or `--workers 1` for older serial runs. Real throughput depends on hardware.

### Evidence-grounded Fermat exploration

Fermat-type topics use a curated baseline (Fermat's Last Theorem and
a generalized Fermat survey) and distinct systematic power-equation sweeps.
Each experiment enumerates 65,536 ordered positive pairs and checks z in
the same bounded range using exact powers. The report checker independently
recomputes counts and samples. Model prose is archived, not propagated as
facts; the research pipeline hands off only checked sweeps (or the original
topic for unsupported domains). Drafting requires at least one proved
candidate. These are bounded exploratory computations, not an automated
literature search, universal theorem verifier or novelty detector.
The discovery grammar remains limited to two-variable arithmetic equalities.

### Dual theorem search

The proof mode now searches both the human-reviewed proposition P and its exact
negation (not a model-written approximation) in the same durable iteration DAG.
When budget permits, both polarities receive a candidate, even if model ranking
prefers only one. A certified positive proof yields proved; a certified Lean
proof of the full negation yields refuted; exhaustion yields unknown. Contradictory
receipts fail the run. Fixed recipes add basic induction, cases and witness
attempts. Optional --lean-copilot and --jev now also support proof; Copilot is a
separate bounded candidate using the existing GPU lane and axiom check.
JevAny preferences cannot eliminate a polarity when two slots are available.
A proof/refutation does not cancel already admitted siblings; the next round
is not admitted after a certified verdict. Arbitrary tactic generation and
recursive auxiliary lemma discovery are not implemented. Use a new run ID for
this checkpoint version. The independent report checker checks binding and
receipt consistency, not Lean kernel semantics.

### Optional SageMath experiments

Install SageMath locally (Linux/WSL), then run:

```sh
python3 examples/math-discovery/scripts/deploy.py explore ec-001 --topic "Study inverse doubling orbits on small elliptic curves over prime fields" --sage --rounds 3
```

--sage also works with research and is passed to its explore stage only.
A planner selects at most one typed computation per round; the existing DAG
executes it with SageMath and supplies independently checked evidence to the
review and later discovery stage. No model-generated Python, no implicit
install, no general proof or novelty verdict. Supported operations are documented
in [plugins/sage](../../plugins/sage/README.md). The fixed Fermat sweep is retained
as a separate existing experiment; the Sage option does not override it.
General Lean theorem proof still uses proof with a reviewed proposition.

Inspect the exact math tool catalog without Sage installed:

```sh
go run ./examples/math-discovery -math-tools
```

The planner consumes the same catalog. New operations include linear
congruences, polynomial derivatives, finite-field roots and small integer
matrix determinants. Add a trusted implementation and independent verifier
in the plugin, not another application execution path.

### Provider and MCP modes

The registered math proof, formalization, computation and research-node
workers use a four-minute per-attempt budget rather than the core default
of 20 seconds. Lean/Sage and isolated replay retain their own shorter limits.
After required authentication, protocol, capability and input checks (and the
strict native isolation/replay checks when enabled), deployment publishes the
connection with proof_execution=pending. The ordinary one-shot proof health
check observes each proof for up to five minutes while the service accepts
requests. A failed/cancelled job, observation timeout or consistent unproved
receipt reports degraded health and leaves the service running; it never
certifies a proof. The first unsuccessful check ends this health observation.
The supervisor still stops its children on protocol/security failure,
inconsistent proof evidence, child exit or operator shutdown. Status and
diagnostic logging is bounded; the database is retained. Health is a startup
snapshot, not a continuous monitoring or capability-disable mechanism.
Inspect persisted job results locally for full diagnostics.

Use --provider openai-compatible with a full compatible chat-completions URL,
model ID, and STEPHARBOR_LLM_API_KEY in the environment. The shared typed output
policy validates JSON and performs at most two corrections. --chat-token-field
can select max_completion_tokens instead of max_tokens. Cloud deployment does
not start Ollama; the old Ollama embedding memory is not supported in cloud mode.

```sh
python3 examples/math-discovery/scripts/deploy.py explore cloud-001 --topic "Study cyclic groups" --provider openai-compatible --endpoint 'https://YOUR_PROVIDER/v1/chat/completions' --model 'YOUR_MODEL_ID' --sage
```

For an external MCP agent, set a local STEPHARBOR_TOKEN (32–512 bytes) and start:

```sh
go run ./examples/math-discovery -serve-math -sage -db math-tools.db -lean-project examples/math-discovery/lean
```

Use -math-compute-only with Sage if Lean is not installed. The service never
requires an LLM. General propositions are limited to a human-reviewed
-theorem-file; external input may supply typed arithmetic and fixed recipes.
The existing plugins/mcp stdio bridge (Go 1.25, build in that directory with
 go build -o stepharbor-mcp .) connects using STEPHARBOR_URL and the same token.
Discover registered capabilities with list_workflows and describe_workflow:
math-catalog, math-compute, math-prove, math-refute, math-research. Submit tasks
via submit_run and inspect get_status/get_result; math-research is a bounded
external-agent-directed DAG using create_graph/append_nodes/seal_graph or
submit_workflow, not an autonomous model loop. Use get_partial_result on an open graph before adding evidence-driven nodes. Dependencies enforce ordering;
callers supply explicit inputs. The service is loopback-only, single operator,
not a public multi-tenant endpoint. Cloud API compatibility and real Lean/Sage
acceptance must be checked on the selected installation.

### External proof iteration and memory

math-proof-catalog describes allowed actions and fixed recipes. Proof receipts
include bounded parsed goal displays and Mathlib find premise names when
available, not a semantic AST. Append one action in math-research with a
matching unfinished parent receipt; named apply/exact must have been retrieved
from that parent. Lean rechecks the full path. math-memory retrieves verified
initial recipes for the exact proposition and project from the existing SQLite
knowledge catalog; successful receipts are saved automatically and replayed
before certification. Operator -math-max-nodes sets the per-graph cap (1–128,
default 24); the client can seal early but cannot raise it. New binding identity
requires new run IDs; old data is retained. This is not an arbitrary Lean REPL
or vector retrieval service.

### Recursive lemma composition for external agents

Discover ReviewedGoals via math-proof-catalog (conservative outer conjunction
subtrees). A proof input selects Goal or typed Equality, not both. In
math-research, prove subgoals and append Path=combine depending on 1–4
certified positive parents. Recursive replay has depth <=4 and source <=32KiB.
Only server-persisted parent proofs are replayed; no client source or receipts.
Each parent is replayed in a distinct namespace before the root proof and axiom
check. Exact conjunctions use And.intro; other goals try fixed tactics and may
remain unknown. Copilot source replay, arbitrary contextual subgoal extraction,
and composite recipe memory are not supported. Use fresh run IDs for this
binding version. Set STEPHARBOR_LEAN_PROJECT to a prepared Mathlib directory
and run go test -run TestRecursiveLemmaReplay -v ./examples/math-discovery
for opt-in real acceptance.

### Native Lean local goal closure

The MCP verifier probes a single unfinished goal using a fixed Lean tactic,
reading the live metavariable context and abstracting its local expressions
with mkForallFVars. SemanticGoal is a bounded rendering, not serialized Expr
or a certificate. The old Go arithmetic display parser is removed. LocalLemma
is offered only when the rendering passes the existing syntax gate. Use
LocalGoal=true and then close-context as before; the exact original theorem
and axiom policy are independently rechecked. One goal, at most 16 locals and
4096 bytes of rendering. Unsupported syntax is not executed. Use new run IDs.


## Agent-defined native propositions (experimental local MCP)

The general-purpose Go proposition DSL is removed. Use native Mathlib proposition strings; existing bounded Equality and reviewed Goal contracts remain. Build the isolated image first:

```bash
docker build -f examples/math-discovery/scripts/native-lean.Dockerfile -t stepharbor-native:local examples/math-discovery/lean
IMAGE=$(docker image inspect --format '{{.Id}}' stepharbor-native:local)
python3 examples/math-discovery/scripts/deploy.py mcp --client doubao --prepare --native-lean-image "$IMAGE"
```

```json
{"Path":"simp","Proposition":"∀ n : ℕ, n + 0 = n"}
```

Discover the live schema and NativeEnabled before use. Submit a Proposition alone to math-formalize; submit the object above to math-prove or math-refute, or as a Proof node in math-research. Recipes: simp, omega, aesop, decide, exact. Native DAG edges currently enforce ordering only; native receipts cannot be used for certified lemma composition or math-memory. Startup probes the isolated backend, and MCP deployment checks formalization and proof replay. Native.ReplayStatus=matched is experimental; ProofStatus=unverified. The deployment script disallows native experimental mode with a Cloudflare tunnel. Use new run IDs and preserve existing databases. Existing local goal closure and proof memory apply only to Equality or reviewed Goal. Actual native MCP/DAG acceptance and production certification remain pending.

Native Lean now reuses the shared `plugins/executor` Docker runner; the previous Python Docker supervisor is removed. Deployment Python supervises installation and service processes, not mathematical containers. Candidate and replay each use an independent container with a fixed resource profile.


## Local autonomous research agent (shared Harness)

First start the existing local math MCP service as above (configure the
isolated image for native Lean and optionally Sage). Run the agent using
an installed Ollama model in another terminal. No second math server or
executor is needed.
```bash
STEPHARBOR_TOKEN="$(cat "$HOME/.local/share/stepharbor/math-mcp/math-mcp/internal.token")" \
  go run ./examples/math-discovery -agent-topic "Study doubling on a finite cyclic subgroup" \
  -id cyclic-agent-01 -agent-turns 6 -db math-agent-v1.db
```

Use the private internal service token, never the remote MCP token or
model context. The optional -agent-service accepts the existing literal
loopback HTTP endpoint (default 127.0.0.1:8787). Model settings use the
existing -provider, -endpoint and -model flags.

Each Harness turn proposes up to three independent math jobs in one sealed
math-research DAG. The service owns validation, parallel work and evidence;
the agent process owns decisions and result inspection. Stable tool keys
identify graphs, and node IDs bind the exact action input. Conflicts are
rejected. The limit is 1–8 logical turns including answer. Each tool wait
is bounded to five minutes; stopping the wait does not cancel service jobs.
Oversized results explicitly omit evidence and reference the durable graph.
Oversized context stops generation without silently truncating evidence.

Resume with the same database, ID, topic, model, endpoints, turn limit and
unchanged math service deployment and durable storage, adding -resume.
Do not switch the backend version or purge evidence for a resumed run.
Model output is a JSON action proposal, not provider-native tool calling;
the model summary remains unverified. Cross-graph certified lemma
composition is not supported by this agent adapter. Existing parallel
Search strategies remain distinct. Real Ollama quality and production
native certification are not yet verified.

The autonomous agent now uses `harness.RunService` for generic decision, service discovery, submission, evidence reading and recovery. The math application provides only its domain prompt, model call and budget. The adapter has a new workflow version; previous experimental agent checkpoints are preserved but cannot be resumed across versions. Use a new run ID, not database deletion.

The Harness agent now pins the registered math DAG's `binding_id` during discovery and checks it on every graph request. This reuses the existing version-scoped service identity, including configured Lean/Sage backend versions. The same binding version with replaced storage is not detectable; keep the original durable math service database. Use a new run ID after this experimental agent version change, preserving old data.

Math input schemas reuse `llm.Schema[T]()` and advertise only configured Lean/Sage operations; admission remains authoritative for semantic and parent-dependent constraints. An inconclusive native fixed-recipe attempt returns `Native.Status=unknown`, `ProofStatus=unverified`, without replay evidence. The expensive Native Lean workflow is manually triggered; ordinary CI retains fast regressions. Record real operator acceptance on the exact revision before merge. Use new run IDs and preserve old databases.

### Optional warm Lean session

CLI and MCP use the same `plugins/cache.Reader` with its managed Release policy lifecycle and the existing
Lean execution lane when the optional session is enabled. The cache stores
only a live diagnostic interpreter, not proof receipts. Operator SIGHUP
removes the old session after active borrowing ends, then warms a fresh one.
Failed warmup retains the independent check path. Configuration changes
require a service restart; keep project dependencies immutable during use.
Successful proofs still require independent Lean checking and axiom auditing.
