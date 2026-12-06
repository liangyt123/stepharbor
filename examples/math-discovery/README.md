# Mathematical discovery example

Two public-mathematics modes using StepHarbor native DAG and local Ollama inference: a reproducible integer-polynomial verification benchmark (no topic), and exploratory research on a user-supplied question. Neither certifies novel theorems or investigates cryptographic security.

## Start with your own question

```sh
sh examples/math-discovery/scripts/run.sh online fermat-001 --topic "Study Fermat's Last Theorem and possible elementary approaches" --rounds 2
# offline topology fixture (no inference)
sh examples/math-discovery/scripts/run.sh offline fermat-demo --topic "Fermat's Last Theorem"
```

Windows PowerShell: `powershell -File examples/math-discovery/scripts/run.ps1 -Mode online -Id fermat-001 -Topic "Fermat's Last Theorem" -Rounds 2`.

Topic mode uses a bounded native DAG: plan → background/approach/experiment → critical review, then the next plan depends on the review. One round by default (maximum eight, five nodes each). MiniCPM5-2B is the only required model. Reports contain the original topic, each node's unverified prose, actual dependency structure, and optional independently verified finite integer-power checks. It does not run model-generated code, search the web, prove arbitrary Lean theorems, or use the benchmark's Qdrant collection. All theorem-level conclusions remain unverified; finite checks cannot prove Fermat's Last Theorem. Resume with the identical topic, model, round count, mode and ID plus `--resume`. The original benchmark remains available below.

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

For a 6 GB GPU set OLLAMA_NUM_PARALLEL=1 and OLLAMA_MAX_LOADED_MODELS=1 in the Ollama server environment before starting the server. The default MiniCPM5 model requests an 8192-token context and at most 4096 generated tokens for deep reasoning. Actual GPU usage depends on the installed model and server.

## Flags

| Flag | Default | Meaning |
| --- | --- | --- |
| -model | openbmb/minicpm5-2b | Shared local reasoning model |
| -decision-model | same as -model | Candidate ranking; explicit empty uses rules; offline always uses rules |
| -db | math-discovery.db | SQLite workflow storage |
| -id | math-demo-002 | Logical run ID |
| -rounds | 3 | 1–32 generate/verify rounds |
| -timeout | 10m | Context deadline |
| -offline | false | Deterministic fixtures |
| -feedback | true | Include curated references and prior round counts in prompt |

Use fresh IDs for independent runs. Do not assume reusing an ID resumes a run: the underlying submission API rejects duplicate IDs. Durable state is retained in SQLite. Use `-resume` with the same ID, database and workflow configuration to await an existing run. The v8 workflow plan is incompatible with older plan versions; use fresh IDs for new experiments. Cancellation of the CLI wait is not equivalent to durable cancellation.

## Workflow and output

Each round has three declared durable stages: Generate → Decide → Verify. Decide records the actual candidate evaluation order; every candidate is still checked by the deterministic verifier. The model returns at most eight structured pairs of coefficient arrays. Exact comparison verifies equality over integers; symmetric pairs and trailing zeros are normalized for deduplication across rounds in the same workflow. No model-generated code is executed.

The JSON report contains model settings, cumulative counts, round count, unique candidate count, per-round History and Evidence. Evidence includes a normalized key for valid candidates and the first differing coefficient for rejected identities. In three-round offline mode the expected totals are 1 accepted, 3 rejected, 2 duplicates and 0 invalid. Offline fixtures are deterministic and do not demonstrate learning.

## Limitations

Equal coefficient vectors do not establish novelty. Feedback includes counts and up to three references from a five-entry curated public polynomial corpus. Optional shared memory and bounded Lean formal verification are available in adaptive mode. Adaptive mode uses StepHarbor's native durable DAG. Research plans dynamically append candidate verification nodes and a multi-parent evidence join; successive plans depend on the previous join. The application keeps the bounded benchmark policy, not a separate scheduler. Optional model-based ranking is advisory and does not establish mathematical truth or novelty. This example does not investigate real cryptographic systems or reproduce undisclosed attacks. Online inference and GPU usage require local validation.

## Optional lightweight decision model

Reuse Ollama's Qwen2.5 0.5B model for candidate ordering on this bounded polynomial benchmark. This is an ordinary small instruction model, not a trained Jev policy. It returns a permutation of candidate indices; invalid, duplicate or incomplete permutations and service errors fall back to deterministic rules. The report records one decision source per completed decision stage. Offline mode never contacts Ollama. All candidates remain subject to exact verification.

```sh
ollama pull qwen2.5:0.5b
go run ./examples/math-discovery -decision-model qwen2.5:0.5b -rounds 3 -id ranked-001
```

The decision model requests a 2048-token context, at most 128 generated tokens, and `keep_alive: 0` to release its allocation after ranking. Actual model switching latency and memory usage depend on the Ollama server. The default ranking model now reuses the selected generation model; an explicit empty decision model uses rules.

## Adaptive research branches

Adaptive mode now uses the native StepHarbor `BindDAG` API rather than a second graph scheduler. The earlier `BindSearch` implementation is resume-only with `-legacy-search -resume` for existing run IDs. The parent proposes candidate comparisons, ranks them, skips already-seen valid pairs, and spawns one durable child verification per remaining candidate up to the evaluation budget. The join records results in ranking order. The first accepted result (or first rejected result when none is accepted) becomes the parent of the next batch; when feedback is enabled, its bounded evidence is included in the next model prompt. The report contains the explicit branch IDs and parent IDs, completion statuses, number of issued children and terminal search status. ResearchNodes is a rooted lineage projection for prompt feedback; GraphNodes records actual execution dependencies, including multi-parent joins. Ranking is not a mathematical proof.

```sh
go run ./examples/math-discovery -adaptive -offline -rounds 3 -max-candidates 5 -id branches-001
go run ./examples/math-discovery -adaptive -offline -rounds 3 -max-candidates 5 -id branches-001 -resume
go run ./examples/math-discovery -adaptive -decision-model qwen2.5:0.5b -rounds 8 -max-candidates 32 -id branches-online-001
```

Each round issues at most eight children. The budget caps all issued children, including failures; the engine stops on exhausted rounds, exhausted candidate budget or no remaining candidates. The offline fixture demonstrates branching and budget accounting only. Use the same mode, model, feedback, limits, ID and database when resuming. The adaptive workflow has its own identity. Model calls are read-only inference and may repeat on retry; this is not a strict token or wall-clock compute budget. A timed-out join does not guarantee child cancellation.

## Shared verified knowledge (optional)

The existing Qdrant service and Ollama embedding API provide semantic retrieval without a separate Python embedding service. Start Qdrant, then pull the embedding model:

```sh
docker compose -f examples/math-discovery/compose.yaml up -d
ollama pull nomic-embed-text
go run ./examples/math-discovery -adaptive -shared-memory -rounds 3 -id memory-001
go run ./examples/math-discovery -adaptive -shared-memory -rounds 3 -id memory-002
```

Each new run retrieves up to eight prior coefficient comparisons from a dedicated collection. Only typed candidates with a matching deterministic verdict are accepted. The retrieved snapshot is persisted as part of the input, so resume never substitutes a new snapshot. The model receives bounded, reconstructed mathematical examples, not free-form database text. Shared examples do not count as evidence from the current run and are not silently treated as new discoveries.

After the workflow returns, its valid accepted/rejected comparisons are embedded and upserted under stable IDs derived from normalized candidate keys. Identical examples overwrite their existing point; no duplicate records are created on retry. Publication is outside the workflow transaction: if it fails, the completed result remains in SQLite and repeating the original command with `-resume` retries publication. `MemoryPublished` counts successfully upserted unique points, not necessarily new points. `SharedEvidence` contains the retrieved snapshot. The collection is local to this benchmark; it is not a general mathematical corpus. Offline mode never calls either service and rejects `-shared-memory`. The default without this flag still requires no Qdrant.

## Optional Lean 4 / Mathlib4 formal verification

Install [Elan](https://github.com/leanprover/elan) (provides `lean` and `lake`). The bundled Lean project pins Lean and Mathlib to v4.24.0. Prepare the project once:

```sh
cd examples/math-discovery/lean
lake update
lake exe cache get
cd ../../..
go run ./examples/math-discovery -adaptive -offline -lean-project examples/math-discovery/lean -rounds 2 -max-candidates 4 -id lean-001
```

The same flag works with online inference and optional shared memory. Offline here means no Ollama/Qdrant; explicitly enabling Lean invokes the installed local proof checker. The default without `-lean-project` remains dependency-free with respect to Lean. Keep the prepared project unchanged when resuming a proof-enabled run; its toolchain and dependency manifest are hashed into the parent workflow version. Use a fresh run ID when changing proof configuration.

Every valid adaptive child first runs the existing exact verifier. A separate durable proof stage builds a Lean theorem from bounded integer arrays, with no model-generated source or tactics. For equal arrays it proves equality for every integer input using Mathlib's `ring`; for unequal arrays it finds a concrete integer counterexample and proves non-universal equality using `norm_num`. The degree bound ensures that a nonzero difference cannot vanish at all nine tested integers. Lean has a 20-second per-attempt limit. Proof checker errors and timeouts are reported separately and do not upgrade a candidate to formal proof or invalidate the independent exact comparison.

Each research node reports an optional `Proof` object with status (proved, refuted, error), the exact Lean source and its SHA-256, and checker diagnostic on failure. Shared knowledge still stores independently validated comparisons, not claims that a remote proof was checked. This implementation is limited to the existing polynomial benchmark; arbitrary theorem formalization, proof search, and model-generated tactics are not implemented.

Run the opt-in real checker integration test after preparing Mathlib (Linux/macOS syntax; on PowerShell set the equivalent environment variable):

```sh
MATH_DISCOVERY_LEAN_PROJECT="$PWD/examples/math-discovery/lean" go test ./examples/math-discovery -run '^TestLeanIntegration$' -count=1
```

## Optional AI proof search (LeanDojo / ReProver)

Use [LeanCopilot v4.24.0](https://github.com/lean-dojo/LeanCopilot/tree/v4.24.0), the LeanDojo team's native integration of its pretrained ByT5 tactic generator and Aesop search. This avoids a separate Python LeanDojo tracing and proof-search runtime. The search backend uses the built-in models, not Ollama; the Python LeanDojo package and retrieval-augmented ReProver checkpoint are not separately installed. Upstream also provides premise selection from a fixed library snapshot; this adapter calls `search_proof`, not a separate `select_premises` stage.

Install upstream prerequisites (Elan, Git LFS, CMake and C++ compiler as required by the platform). For Windows, WSL/Linux is recommended; native Windows may require adding the upstream native library directory to PATH. Prepare the separate project:

```sh
cd examples/math-discovery/lean-copilot
lake update
lake exe cache get
lake exe LeanCopilot/download
lake build LeanCopilot
cd ../../..
go run ./examples/math-discovery -adaptive -offline -lean-project examples/math-discovery/lean-copilot -lean-search -rounds 1 -id copilot-001
```

The proof stage first invokes `search_proof` (30-second attempt) on the same bounded polynomial proposition. If search fails, it uses the existing fixed Mathlib proof template (20-second attempt). The report distinguishes `Proof.Backend` and retains failed search source, hash and diagnostic in `Proof.Search`. Warnings, including admitted-proof warnings, are treated as errors. The existing exact Go verdict is independent of both paths. A successful search indicates Lean accepted the theorem, not that the theorem is new or that a neural tactic was necessarily used; Aesop may solve goals with symbolic rules.

Search is opt-in and uses a distinct workflow configuration/version. Keep the prepared project and dependency manifest unchanged when resuming. Model downloads and native compilation are one-time setup costs; actual memory use, model selection and platform support require local validation. The upstream models may run on CPU or supported GPU. This is a bounded benchmark, not unrestricted theorem generation.

To exercise the real backend, run:

```sh
MATH_DISCOVERY_COPILOT_PROJECT="$PWD/examples/math-discovery/lean-copilot" go test ./examples/math-discovery -run '^TestCopilotIntegration$' -count=1
```

## Bounded autonomous goal selection (optional)

`-research-goals` tracks six coverage targets: equal and unequal constant, linear, and higher-degree integer polynomial comparisons. The next round targets an uncovered category; only a deterministically rechecked result from the current run satisfies a goal. Completion of all six targets seals the native DAG early (or stops the legacy search workflow). Candidate and round limits still apply. This is coverage of a public benchmark, not a test of mathematical novelty.

`-jev` enables those goals and uses the local [JevAny](https://github.com/SimpleJev/JevAny) typed decision API at `http://127.0.0.1:8008/v1/systemone` to choose the next uncovered category and round width. The request uses choice questions and the loaded model alias. Choices outside the allowed set or selected probabilities below 0.5 trigger deterministic fallback. The model cannot expand the budget, mark a goal complete, or change a proof verdict. The report records each completed round's chosen goal, width, source and model preference probability, and any remaining goals. No external service is required for rule mode.

```sh
go run ./examples/math-discovery -adaptive -research-goals -offline -rounds 10 -max-candidates 16 -id coverage-001
```

For JevAny, follow its official deployment instructions in a separate environment. For example, from an upstream checkout use `python -m pip install -e '.[serve]'` and:

```sh
jevany serve --checkpoint SimpleJev/JevAny-Qwen3.5-4B-LoRA --device cpu --dtype bf16 --host 127.0.0.1 --port 8008
```

Once the service is ready:

```sh
go run ./examples/math-discovery -adaptive -jev -decision-model qwen2.5:0.5b -rounds 10 -max-candidates 32 -id jev-001
```

The 4B checkpoint requires about 8 GB of BF16 weights before runtime overhead; CPU deployment is optional and needs sufficient RAM (upstream suggests about 12 GB free). It does not fit a 6 GB GPU in the documented BF16 mode. Ollama remains the default inference backend; JevAny is a separate optional policy service, not trained specifically on this benchmark. The rule fixture demonstrates convergence, not autonomous mathematical discovery. No framework or general DAG changes are included.

## Consolidated setup and execution

Prerequisites: Go, CGO/C compiler, Python 3, and for online profiles Ollama and Docker Compose (Docker Desktop with WSL integration on Windows). The launcher starts an installed Ollama server when needed and sets OLLAMA_NUM_PARALLEL=1 and OLLAMA_MAX_LOADED_MODELS=1 for new processes. Existing servers retain their own settings. The generator requests keep_alive=0. No privileged system packages or firewall changes are made; JevAny remains separately managed.

| Profile | Components |
| --- | --- |
| offline | Go fixtures, SQLite, coverage check |
| online (default) | Ollama generation/ranking/embedding, Qdrant |
| lean | online + Lean/Mathlib |
| copilot | online + LeanCopilot |
| jev | online + separately started JevAny |

Linux / WSL / macOS:

```sh
sh examples/math-discovery/scripts/run.sh online research-001
# same profile and ID to retry or resume
sh examples/math-discovery/scripts/run.sh online research-001 --resume
```

Windows PowerShell:

```powershell
powershell -File examples/math-discovery/scripts/run.ps1 -Mode online -Id research-001
```

The setup script checks dependencies, pulls required Ollama models, waits for Qdrant readiness, optionally prepares the selected Lean project and runs Go tests. The run script uses a durable SQLite file under `results/`, checks the JSON report independently, then moves it into its final filename. Use a new ID for each experiment. Keep the same profile when resuming. The script uses the coverage benchmark and a maximum of 32 issued children / 10 rounds, not an open-ended search. Native LeanCopilot prerequisites must already be installed; use WSL for easier Linux-native build support.

The Python report checker uses only the standard library. It checks normalized keys, exact polynomial verdicts, coefficient mismatches, counts, branch lineage, goal coverage and proof source hashes. It does not replay Lean or certify novelty. `PriorKnown` and `NewToSnapshot` compare the run's unique verified examples against the retrieved snapshot (at most eight examples), not the entire database or mathematical literature. `ProofCounts` counts reported checker outcomes. Zero missing goals means benchmark coverage, not scientific discovery.

### Automatic startup and WSL

The shell and PowerShell wrappers share the same Python launcher. Run automatically checks dependencies, starts Ollama on loopback if no service is reachable, downloads only missing models, starts Qdrant if needed, and prepares the selected proof backend. Setup remains available as a separate preparation-and-test command. Lean profiles install user-local Elan when absent (official installer on Linux/WSL/macOS or winget on Windows); pinned Lean/Mathlib dependencies are then prepared with Lake. LeanCopilot still requires native build prerequisites, and JevAny must already be running. The launcher does not install Go, Python, Docker, Ollama or OS-level compiler packages.

In WSL, the launcher prefers `ollama.exe` over a Linux Ollama CLI. It checks localhost and the Windows host gateway, and forwards the chosen OLLAMA_HOST to Windows commands via WSLENV. It verifies the model list against the exact HTTP server that Go will use. If Windows Ollama is bound only to localhost under WSL NAT, use [mirrored networking](https://learn.microsoft.com/windows/wsl/networking) or configure a restricted listener manually. The script does not change Windows networking or expose Ollama to the LAN automatically.

Optional explicit service base URLs (also used by direct Go commands):

```sh
export MATH_DISCOVERY_OLLAMA_URL=http://127.0.0.1:11434
export MATH_DISCOVERY_QDRANT_URL=http://127.0.0.1:6333
export MATH_DISCOVERY_JEV_URL=http://127.0.0.1:8008
```

Explicit endpoints take priority and must be reachable; the launcher will not start a competing local service for an explicit endpoint. Keep endpoint configuration consistent on resume. All defaults remain localhost. Ollama logs for automatically started processes are in `results/ollama.log`. A running service is retained after the experiment for future runs.

## Native dynamic DAG (default adaptive backend)

This example now targets the DAG-capable main branch. Each graph starts with one planning node. A durable planning checkpoint appends only selected candidate verification nodes and a join node in one atomic batch. The join depends on the plan, all selected candidate results and (after the first round) the previous join's evidence state. The next planning node depends on the completed join. On convergence or budget exhaustion the final node seals the graph.

The framework controls dependency admission, persistence, retries and result hydration. Application code only builds the next bounded batch, reconciles an ambiguous Append response by stable node IDs and evaluates mathematical coverage. The completed report includes GraphNodes (actual hydrated dependency IDs and terminal status) alongside the original ResearchNodes evidence projection. The node budget is at most max-candidates + 2 * rounds. Online execution retains one worker for small GPUs; the offline no-proof profile can use two.

```sh
sh examples/math-discovery/scripts/run.sh offline dag-001
sh examples/math-discovery/scripts/run.sh online dag-002
sh examples/math-discovery/scripts/run.sh online dag-002 --resume
```

DAG run identity differs from the previous adaptive Search identity. Use fresh IDs for new experiments. To resume a pre-DAG run, call the original Go command with the original parameters and add `-legacy-search -resume`. A failed graph node blocks dependent nodes; the CLI reports graph failure instead of claiming convergence. The caller's deadline limits observation; it does not promise cancellation of external inference. The present graph expands through evidence joins, not arbitrary multi-directional mathematical hypothesis merging. No framework-core changes are made by this example.

## Single-model deployment (default)

The shared default is defined in `models.json`: `openbmb/minicpm5-2b`.
The online launcher downloads only this one model if absent. It reuses that
same model for deep generation (thinking enabled) and candidate ranking
(thinking disabled); these are two modes of one general-purpose model,
not a dedicated one-pass System One network. A short keep-alive between
generation and ranking reduces model reloads; ranking requests release it.
For MiniCPM5-2B both modes use an 8192-token context, with up to 4096 generated tokens for deep reasoning and 256 for ranking. The [official Ollama model](https://ollama.com/openbmb/minicpm5-2b) defaults to Q4_K_M (1.6 GB) and supports the think switch. The actual memory use must be verified
locally.

```sh
sh examples/math-discovery/scripts/run.sh online minicpm-001
```

If nomic-embed-text is already installed, the launcher reuses it and
starts Qdrant. If it is absent, the launcher skips vector memory and
Qdrant without pulling another model. SQLite durable checkpoints and
within-run evidence feedback remain available. Set
`MATH_DISCOVERY_SHARED_MEMORY=off` to disable vector memory explicitly,
or `required` to require the existing embedding model (fails without
downloading it). Keep the same memory setting and model on resume.
The default online profile does not download a separate small ranking
model or dedicated System One model. Explicit copilot and jev profiles
still require their own optional dependencies; use online for the
one-download constraint. No comparison run is started automatically.

To override the single model, set `MATH_DISCOVERY_MODEL` before launch
or edit models.json. Earlier examples showing explicit old model names
are optional compatibility examples, not setup requirements.

## Formal theorem research (bounded first implementation)

Provide a trusted, single-line proposition, not a Lean program. For example:

```sh
printf '%s\n' '∀ x : ℤ, x + 0 = x' > theorem.txt
sh examples/math-discovery/scripts/run.sh research theorem-001 --theorem-file theorem.txt --rounds 5 --max-attempts 15
```

This profile prepares Mathlib automatically and uses the same installed model. The DAG begins with a planner, appends up to three distinct fixed tactic recipes, verifies each against the unchanged proposition, then joins the receipts. Failed diagnostics inform the next selection; success or budget exhaustion seals the graph. The model cannot emit executable Lean. The accepted proposition syntax is deliberately restricted; do not use untrusted proposition files. The verifier uses the pinned Mathlib environment, warning-as-error, heartbeat and process deadlines. The axiom receipt must be present and contain only propext, Classical.choice or Quot.sound (or no axioms); all other axioms, including sorryAx, fail verification. No additional imports or user axioms are generated. The report contains the exact checked source, hash and verdict, not an independent proof replay. Offline mode tests topology and must never claim proof. This is bounded whole-goal tactic selection, not yet automatic natural-language formalization, arbitrary lemma synthesis, proof-state extraction or general proof composition.

For Fermat, the expression `∀ a b c n : ℕ, 0 < a → 0 < b → 0 < c → 2 < n → a ^ n + b ^ n ≠ c ^ n` is an example of a user-confirmed proposition; these limited tactics should not be expected to prove it. Use online --topic to investigate mathematical approaches separately.

### Verified conjunction decomposition

For an unambiguous outer `A ∧ B` (wrap quantified subgoals in parentheses),
the planner allocates the existing attempt budget across both unresolved
subgoals, keeps separate recipe histories, and records their independent
Lean receipts. Only when both are verified does the native DAG append a
composition node depending on the actual two successful proof nodes and
the join. The complete original proposition is rechecked with both
replayed proofs and `And.intro`. Unverified or altered receipts cannot
be composed. For example:

```sh
printf '%s\n' '(∀ x : ℤ, x + 0 = x) ∧ (2 + 2 = 4)' > pair.txt
sh examples/math-discovery/scripts/run.sh research pair-001 --theorem-file pair.txt
```

The composition node is one additional structural verification, not an
extra model proposal. This is a deliberately limited structural split,
not arbitrary lemma synthesis or recursive proof-state decomposition.
Use new run IDs for the v2 theorem graph.

### Recursive conjunction search (v3)

Nested outer conjunctions are recursively decomposed to at most eight
leaf targets (depth three). Each leaf has a stable path ID, independent
recipe history and a fair share of the global attempt budget. A final
composition node directly depends on all verified leaves, reconstructs
the nested And.intro proof term and rechecks the original statement.
Failed Lean receipts also record up to four bounded goal-display lines
from diagnostics; these are planning hints, not executable subgoals.
This is still structural decomposition, not a general Lean proof-state
API. Use new run IDs for v3.

To exercise real Lean leaf checks, nested composition and rejection of a false statement after Mathlib setup (no Ollama needed):

```sh
MATH_DISCOVERY_LEAN_TEST_PROJECT=examples/math-discovery/lean go test ./examples/math-discovery -run '^TestRecursiveCompositionRealLean$' -count=1 -v
```

The standard fast CI uses deterministic mocks and skips this optional integration test unless the prepared project is supplied.

### Bounded proof-path continuation (v4)

The planner may choose a fixed opening action such as `intro` or
`constructor`. When a failed Lean receipt contains remaining goal
display lines, the next plan may select a path such as `intro/simp`
or `intro/constructor/simp`. Each extension has a direct DAG dependency
on the actual failed attempt for the same target. The renderer translates
only exact allowlisted action names to Lean tactics; the full path is
replayed from the unchanged proposition (no live Lean state or generated
source execution). A path has at most four recipe segments. The existing
global candidate and round budgets still apply. Successful leaves
replay their complete path during final composition. Offline fixtures
retain the original deterministic strategy order; mocked tests exercise
continuation separately. Use new IDs for the v4 theorem graph.

### Local Mathlib premise selection (v5)

When a real Lean attempt leaves goals, the verifier replays its trusted
prefix and invokes Mathlib's local `find` tactic, with a 20-second probe
deadline and bounded output. Up to eight parsed declaration names are
saved in the failed receipt. The next planner can choose
`intro/apply:Nat.add_zero` or an `exact:` action only if that name was
returned by the actual predecessor on the same target. Root-qualified
quoted names are rendered from a strict identifier grammar, not model
code. The full proof is replayed and kernel/axiom checked. No network
search, embedding index or additional model is required. Search misses
fall back to existing proof actions. A retrieval probe never counts as
a proof. The current implementation is a bounded local premise selector,
not full semantic library retrieval. Use new IDs for v5.

With a prepared Mathlib project, run the optional real premise retrieval and named-theorem replay test:

```sh
MATH_DISCOVERY_LEAN_TEST_PROJECT=examples/math-discovery/lean go test ./examples/math-discovery -run '^TestMathlibPremisesRealLean$' -count=1 -v
```

### Model-proposed auxiliary arithmetic lemmas (v6)

In online formal theorem mode, after a failed attempt with remaining goals,
the planner may propose one independent auxiliary equality for an
unsplit goal. A typed proposal contains a Nat/Int domain, arithmetic
expressions using x/y, bounded literals, +, -, *, and pow(base,n), a
fixed proof recipe and a fixed application strategy. The Go parser
accepts only the small arithmetic AST and renders Lean itself.
The DAG appends an independent lemma check and a dependent goal check.
The latter is skipped if the lemma failed, otherwise the trusted
source is reconstructed, replayed, and the original goal is checked
again with the auxiliary in context. Both checks reserve the existing
global attempt budget. No extra model download, arbitrary generated
Lean code, or new axioms. This is an initial bounded synthesis mode,
not general theorem invention or a guarantee of useful lemmas.
Use a fresh ID for v6.

### Local proof memory (v7)
Online formal research indexes successful and failed ordinary Mathlib receipts in the existing SQLite database. Lookup matches exact leaf statement text and pinned Lean/Mathlib environment identity; matching successful recipes rank first among currently authorized candidates, and historical failures are demoted, not excluded. A new run snapshots hints in the root DAG input, so resume does not reread a changing index. All selected paths still undergo a fresh Lean check. Mock/offline and auxiliary receipts are excluded. Writes are idempotent and happen after the DAG closes. This is exact-match recipe memory, not semantic retrieval or a general library of generated lemmas. Use new IDs for v7.

### Natural-language formalization drafts

```sh
sh examples/math-discovery/scripts/run.sh research fermat-draft --topic "Find an elementary proof of Fermat's Last Theorem"
# Review results/fermat-draft.json and results/fermat-draft.theorem.txt.
# Edit the proposition if necessary. Explicitly select the reviewed text:
sh examples/math-discovery/scripts/run.sh research fermat-proof --theorem-file examples/math-discovery/results/fermat-draft.theorem.txt
```

The first command only uses the existing Ollama model to propose a
single-line proposition, explanation, assumptions and limitations. It
does not install Lean, elaborate the draft, or attempt a proof. The
candidate and hash are recorded in the JSON report, and a separate
candidate file is written without overwriting a reviewed file. The user
must confirm the semantic translation and trust the input before
starting the second command with a new ID. In particular an elementary
proof constraint is not captured by the theorem statement. Unsupported
questions produce an explanation rather than an executable candidate.
This is human-reviewed autoformalization, not automatic equivalence
checking or a proof of Fermat's Last Theorem.

### Cross-theorem auxiliary knowledge (v8)
Verified real Mathlib auxiliary proposals are indexed in SQLite by environment, canonical proposal hash, statement and originating goal. A new unsplit goal retrieves up to four candidates using a bounded domain/operator overlap scan (at most 128 records). After an ordinary failed attempt, the highest-ranked remembered proposal is preferred over generating a new one. Both its independent recheck and application to the new goal consume the normal budget; a failed recheck prevents use. The root DAG snapshots the memory, and the report records the selected memory ID. No stored executable code is run. This is lexical retrieval, not semantic similarity or guaranteed usefulness. Use a fresh ID for v8.

### Autonomous bounded conjecture discovery

```sh
sh examples/math-discovery/scripts/run.sh discover explore-001 --topic "Explore integer polynomial identities" --rounds 5
# no Ollama or Lean; topology/receipt fixture only
sh examples/math-discovery/scripts/run.sh discover-offline explore-demo --topic "integer identities" --rounds 2
```

Each round proposes one typed Nat/Int equality, validates it with the
existing Lean adapter, then feeds that actual outcome to the next
proposal. The native durable DAG has two nodes per round (proposal and
verification), with adaptive candidate content, not unrestricted dynamic
expansion. Maximum eight rounds. Invalid or structurally duplicate
conjectures are skipped; failure to prove is not disproof. Verified
real Mathlib conjectures are published to the existing SQLite auxiliary
knowledge index after the run. All findings record their actual proof
receipt, and novelty is always not-assessed. This mode explores a
restricted arithmetic grammar, not arbitrary mathematical conjectures,
and does not certify the user's natural-language topic. Use identical
configuration and --resume for the same run.

### Bounded pruning and exact counterexamples
The theorem planner ranks extendable prefixes using bounded Lean unsolved-goal display hashes (including printed local context), repeated/stagnant display penalties, path depth, and premise matches. Only the top three continuation parents enter each round's candidate frontier; remaining parents are deferred, not proven impossible. Duplicate rendered tactic sequences are excluded. All original recipes remain eligible. Report Pruning counts actual planner observations, not globally distinct states. Discovery and generated auxiliary equalities are checked by bounded exact integer arithmetic before Lean, with Nat subtraction saturating at zero. A concrete unequal assignment yields a refuted discovery (or rejected auxiliary), with an independently checkable witness; no counterexample found does not prove the proposition. No canonical Lean-state equivalence or complete search guarantee. Use fresh run IDs for theorem v9 and discovery v2.

### Adaptive frontier allocation (theorem v10)
The continuation beam now varies between two and six prefixes (or fewer when the frontier is small). It widens on competing prefixes or displayed stagnation/ancestor recurrence, excludes exhausted prefixes, penalizes heavily tried parents, and reserves an exploration slot for a less-visited candidate when possible. Candidate options are interleaved across selected parents rather than allowing one parent to consume the entire 36-option continuation frontier. The global check budget, per-round check limit and depth limit remain unchanged; this is adaptive allocation of candidate opportunities, not an unbounded proof search. New metrics include exhausted parents, ancestor display recurrences, selected parents, peak beam, offered/selected options and planner calls. The independent report checker validates count consistency. Display collisions are still heuristics, not exact state equivalence. Use a fresh theorem run ID.

### Experimental persistent Lean diagnostics
Set `MATH_DISCOVERY_LEAN_SESSION=1` when running formal theorem mode to reuse Lean's native language server and one versioned document for failed proof diagnostics and local premise probes. The pinned Lean v4.24.0 supports textDocument/waitForDiagnostics. Only explicit unsolved-goal diagnostics for the current document version qualify; any timeout, unexpected message, other error/warning, or successful result falls back to independent CLI verification. No LSP result can certify a proof; the standalone kernel/axiom check remains mandatory for success. The session is local to one run, is closed on exit, and is not restored across processes. This is opt-in until tested against a prepared real Mathlib project. Use a new run ID when enabling or disabling it; resume requires the same setting. No additional packages/models are required. Test with `MATH_DISCOVERY_LEAN_TEST_PROJECT=examples/math-discovery/lean go test ./examples/math-discovery -run '^TestLeanSessionRealLean$' -count=1 -v`. Actual tactic/metavariable state is not serialized; Lean may reuse internal snapshots, but proof paths are still replayable source.

Proof and auxiliary memory now use the reusable `plugins/knowledge` catalog. Existing math memory tables are copied once transactionally without being dropped; new writes go to the catalog only. Downgrading to an older example will not see new catalog records. Use one deployed version per database during migration. DAG snapshots and proof rechecks are unchanged.

Ordinary adaptive DAG search now uses the existing `src/search.Strategy` via `plugins/search.IterationPlan`. The original DAG node IDs, binding version and checkpoint fields are retained. New adaptive tasks always use DAG; legacy joined execution remains only for explicitly resuming old IDs. The non-adaptive fixed benchmark and specialized theorem DAG retain their distinct semantics.
