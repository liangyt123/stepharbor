# Architecture audit

Independent Go source audit tool. Run from a module:

    go run ./tools/architecture-audit -root . -output architecture-report

## Generated architecture views

Every audit now writes three complementary outputs:

- `REPORT.overview.mmd`: a compact layer diagram derived from the active Go package import graph. Packages are collapsed into repository layers; arrows point from importer to dependency.
- `REPORT.callflow.mmd`: written when `-focus` is set. It groups Go-type-resolved cross-file calls in the selected package scope. Interface contract candidates are dashed. The default node cap is 24 files (`-max-workflow-nodes`, clamped to 1..64), and the call-flow edge cap is 48. Node labels include up to three function names from that file. Parent directories for the output prefix are created automatically.
- `REPORT.md` and `REPORT.json`: the explanation and full source evidence, including package edges, function calls, unresolved sites, SSA possibilities and review findings.

Example for the Math Discovery example:

    go run ./tools/architecture-audit -root . -focus examples/math-discovery -max-workflow-nodes 24 -output ./stepharbor-reports/math-discovery

The tool re-reads the selected checkout and build profile on each invocation. It does not use runtime telemetry, hand-maintained diagrams, or model-generated descriptions. The overview is based on active Go imports; the focused call-flow is a file-level aggregation of typed source calls. Neither is a business DAG or a runtime execution trace. Runtime topology created from model output or input data cannot be reconstructed exactly from source analysis. Review the planner schema, deterministic admission checks, budgets and termination conditions separately.

### Keeping complex workflows readable

Do not render every function in one graph. Start with the layer overview, then focus one package or example at a time. The call-flow view groups functions by source file, keeps the entry file when a `main` function exists, ranks connected files, and caps nodes. Omitted files are reported. Use the JSON evidence to drill into individual symbols and source locations.

Math Discovery deliberately combines several distinct paths: a bounded exploration plan, iterative theorem/candidate search, proof verification, an externally directed MCP research DAG, and optional Lean/Sage/vector/model integrations. A large combined graph is therefore not automatically a design bug. Prefer separate per-mode views and treat complexity, fan-out, repeated mechanisms and opaque dispatch as review candidates. Do not split or merge code solely to make the picture smaller; preserve planner/validator/executor boundaries, proof evidence, budgets and durable identity.

The Go toolchain selects one build using GOOS, GOARCH, CGO_ENABLED and GOFLAGS
(including -tags). The report records those values. Run separate audits for
other supported build profiles; never merge their package edges into one graph.
Baseline comparison uses the same environment for both checkouts. GOWORK is
disabled to prevent accidental workspace dependencies.

Package edges include active generated source imports for boundary checks;
generated function declarations and tests are excluded from function metrics.
The graph reports fan-in/fan-out, SCCs, representative cycle paths, and depth
on the condensed DAG. Package loading errors stop the audit rather than
publishing a misleading successful report.

The function graph uses go/packages and go/types. Direct calls, concrete
methods, generic instantiations and immediately invoked closures are resolved
using compiler type information. Interface dispatch records a contract edge
when the declaration is in scope, not a claimed concrete implementation.
Function values, indexed function collections, returned functions and other
dynamic dispatch remain unresolved; no name-based guesses are emitted.
Builtins, conversions and external calls are counted separately. Original
cgo source without matching typed syntax is explicitly listed as untyped;
its call-like sites are unresolved. Generated declarations outside the graph
scope are also unresolved when referenced. Every resolved edge and contract
reference is checked, and call-site totals must balance.

Closures use declaration-relative IDs and independent complexity/nesting
findings. Multiple init functions and package initializers have separate IDs.
Source positions are physical file/line/column evidence. Function-line counts
include nested source text. Forwarders and complexity thresholds are review
evidence, not proof of redundant design.

Use -base /path/to/baseline-checkout for regression comparison, and
-core-plugin-boundary -gate to reject new hard core-to-plugin imports.
Findings are compared as a multiset by rule, symbol, file and hardness, not
line number. File moves and inserted/reordered closures may require review.
Only hard violations fail the gate. Self-CI publishes JSON and Markdown.
Thresholds: -complexity 15, -lines 100, -nesting 4.

The tool uses the repository's existing golang.org/x/tools dependency; it is
not imported by runtime packages.

The test suite includes a labeled typed-call oracle (TP/FP/FN), mutually
exclusive platform and custom-tag fixtures, corrupt graph rejection, and
repeat-report determinism. Run the graph-construction benchmark with
`go test ./tools/architecture-audit -run '^$' -bench BenchmarkAuditGraph -benchmem`.
The benchmark excludes Go package loading; it measures graph construction
and validation, not end-to-end audit latency.

SSA local-flow evidence is attached to unresolved sites separately from interface
contracts and resolved edges. It follows local SSA copies, phi joins, concrete
interface boxes and closure/function values with a bounded worklist. It does
not claim exhaustive targets, interprocedural flow, heap alias analysis, or
reflection support. Coverage reports active/generated/typed/untyped files,
static classification, dynamic sites, matched SSA instructions, enriched sites
and unresolved reasons. Coverage is not accuracy or runtime reachability.

`BenchmarkAuditEndToEnd` includes package loading, analysis, validation and
JSON/Markdown serialization on a fixture. The Self-CI workflow also measures
whole-repository audit wall time and maximum RSS (including the baseline
scan) separately from compilation and uploads the timing log. Benchmark
measurements are diagnostic, not hard performance thresholds.

Interprocedural SSA evidence also follows parameters of observed direct calls,
single and tuple returns, and stores directly addressing an SSA allocation.
The analysis is bounded and context-insensitive. These are possible values,
not a complete alias solution, precise call-context proof, or runtime trace.
Whole-repository CI repeats the audit with the same baseline and compares both
report files byte-for-byte; timing stays outside deterministic reports.

The per-site SSA worklist has a fixed traversal budget. Truncated sites are
explicitly flagged and counted; missing targets must not be interpreted as
proof that a call cannot occur. Traversal uses physical source ordering to
reduce nondeterminism when a budget is exhausted.

Alias evidence indexes observed stores by allocation/global identity and
constant field/index paths. Direct pointer parameters and captured closure
variables propagate observed addresses across functions. Unknown indices,
indirect callees, arbitrary heap aliasing and unsafe pointer operations are
not equated. This remains a context-insensitive, partial analysis.

Self-CI also audits separate linux/amd64 purego, windows/amd64 and darwin/arm64
profiles with CGO disabled. These are target source/type audits, not runtime
platform tests. The host-built tool runs with each target's Go environment;
each profile has its own baseline, report, and gate. Unsupported build profiles
fail explicitly instead of being silently merged or reported as successful.

Architecture review candidates are separate from baseline regression findings
and never fail the gate. Source-reference reachability roots include exported
functions, methods, init/main, compiler-directed declarations, package-level
references, generated source references and all observed SSA targets. Private
functions not reached from those roots are candidates, not dead-code proof.
Public top-level functions without typed cross-package references are review
candidates; external consumers and tests are not included. Exact forwarding
candidates require identical signatures and unchanged positional arguments.
Identical nonempty ordinary interface method sets use compiler type identity;
semantic contracts may still differ. Runtime imports of examples/tools/tests
are flagged for review. These are current-build observations only.

The mechanism inventory uses an explicit typed callee catalog for queue state
transitions, persistence, scheduling, synchronization and serialization.
Channel/go/select syntax and exact queue-field equality/inequality predicates
are also recorded. Groups count distinct owners and packages sharing an
operation; they do not prove redundant execution or equivalent state changes.
Unknown APIs, indirect dispatch, different predicate forms and transitive
effects are outside this inventory. Review each site's physical source evidence.
The canonical StepHarbor package identities are recognized even when the
analyzed module has a different module path. Local module-relative catalog
identities remain supported. The downstream oracle exercises the canonical
imports and rejects an unrelated same-named method. Consumers can use
`stepharbor harvest scan architecture-report.json` to select local review
candidates without running another source analyzer.

Structural review groups exact formatted multi-statement bodies with their
compiler signature and typed reference evidence. Forwarding chains follow
strict forwarding candidates and flag cycles. Component overlap compares
exact typed operation sets, requiring at least two shared operations and
one non-concurrency operation; unique operations remain visible. None of
these review-only observations establishes semantic interchangeability.

End-to-end execution review follows bounded SSA control-flow paths and
source-verified internal call edges. Known possible dynamic targets branch
separately from the unknown alternative. Only returned paths with multiple
operation kinds and at least one internal hop are compared. Exact operation
sequences are grouped across distinct physical site routes; entry wrappers
sharing the same physical sites are deduplicated. Contiguous repeats inside
one returned path are separately reported. Each event retains the original
site and call chain. Async/defer/external/unknown effects are opaque; recursion,
loop backedges and depth/work/path budgets limit exploration and are counted
as incomplete entries. This is bounded static path evidence, not an actual
runtime trace, proof of feasibility, or proof of safe removal.

## Example-local reports and website

Run `python3 scripts/generate-example-architecture.py` (Python 3.9+, Graphviz dot) from the repository root. It performs one typed audit for all indexed examples, scopes evidence by example, and writes self-contained HTML, Markdown, JSON and DOT views to `examples/<name>/architecture/`. Use `--example math-discovery` to render one; `--report` reuses an existing audit JSON in CI. HTML opens with a bounded typed construction map (source file → resolved API), groups the construction sites with expandable source evidence, and folds import and source-call graphs into optional views. Review candidates carry rule-specific suggestions. Example README files must not contain hand-maintained Mermaid diagrams; the generator checks both languages. It does not claim to recover dynamic runtime topology or prove business correctness. Self-CI renders both independently generated audit reports and recursively compares outputs. The website workflow generates every report before its verification and publishes the validated build on main.

## Business flowcharts and dynamic logic

Each example report leads with business-flow diagrams where the source declares a workflow or a literal DAG slice. Workflow nodes and `Next` edges are drawn only when their names and transitions are statically explicit. Search diagrams describe the framework's bounded search contract and label their branches as contract behavior, not observed executions.

Dynamic topology is explained in text instead of being expanded into guessed nodes or edges. For each recognized `[]dag.Node` builder, the report describes its function parameters and return type, branch and loop predicates, recursive/closure calls, node-ID expressions, dependency expressions, input expressions, and source location. A dynamic dependency such as `DependsOn: deps` is described as runtime-computed and is not drawn as a fixed edge. Workflow `Run` callbacks, `Flow` stage callbacks and Search callbacks include source-derived branch, state-mutation and return summaries. These summaries explain what the code says may happen; they do not claim that a branch ran or prove runtime feasibility.

The JSON report includes compiler-resolved Workflow Spec and Flow stages, declared `Next` edges, Search strategy callbacks and binding arguments, DAG node literals, dynamic DAG construction rules, explicit configuration fields and recognized component operations. Literal constants are distinguished from symbolic source expressions. Source-origin links follow bounded direct assignments, tuple results, explicit function returns and address-of expressions. They are context-insensitive possible origins, not guaranteed runtime instance identities. No application initialization or runtime telemetry is used.

## L3 flowchart acceptance

The independent regression floor in `tests/website/check_semantic_architecture.py` covers all 21 indexed examples with 85 required typed call, declaration and edge observations. Expectations are based on the pre-#55 example descriptions and current source contracts, not copied from the generated report. Self-CI verifies the floor against fresh reports. To check a generated suite locally, run `python3 tests/website/check_semantic_architecture.py examples`.

L3 means every indexed example has a source-grounded business flowchart for statically known stages/edges, plus a clear source-backed explanation wherever topology or control flow is dynamic. It does **not** require reconstructing arbitrary runtime graphs or claiming full semantic equivalence. The Auto Optimizer regression additionally checks `optimize@1` -> `measure@1`, `trial@1` stages `first -> second`, the `run` child stage, two rounds, five candidates, a 60-second round timeout, TopK=1, and the SQLite/GORM isolated trial path. Dynamic loops and recursive DAG builders must be described from their source predicates and expressions rather than rendered as fabricated fixed edges.

The optional `--require-equivalence` flag remains a stricter research gate and may fail where arbitrary runtime behavior cannot be proven; it is not the L3 flowchart acceptance criterion. The consumer CI additionally audits a real independent memory-only application, with CGO disabled and GOWORK off, and verifies the typed RunTask -> Config -> memory.Storage source chain. PR runs use a temporary candidate source replacement; main runs use exact remote module resolution. This is an integration check, not proof of arbitrary downstream semantic equivalence.
