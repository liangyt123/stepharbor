# Mathematical research — native library first

Load for math-discovery development, architecture review or MCP operation. This is a routing and evidence policy, not an inventory of mathematical definitions or a claim that a capability is installed.

## Ownership and development gate

- Mathlib and Lean: mathematical definitions, type checking, elaboration, theorem search and kernel proof verification.
- SageMath: exact finite experiments, enumeration and computational mathematics.
- StepHarbor: durable tasks, DAG expansion, bounded search, resource admission, cancellation, checkpointing, proof receipts and knowledge reuse.
- Agent: translate the user's question, choose hypotheses and mathematical objects, plan experiments and interpret verified results.

Before writing code, inspect the actual pinned version of Mathlib or SageMath, relevant existing plugins and their tests. Name the closest native API and the concrete gap it leaves. Prefer direct native terms and standard library definitions where a supported, isolated contract exists. Do not create a parallel Go representation of sets, subgroups, maps, fields, curves or other mathematical objects just because the current adapter cannot express them. Do not duplicate an existing scheduler, theorem search or knowledge store.

A missing safe native input path is an execution-boundary gap, not evidence that Mathlib lacks a definition. Extend the existing Lean integration where justified; do not introduce another engine. Keep a temporary typed input only for a demonstrated safety or compatibility need. Do not expand it indefinitely. Review the retirement ledger at every related change. Retire superseded code only after real native acceptance and caller migration; preserve user data.

## Native Lean trust boundary

Lean is an executable language. The existing trusted Project.Check, diagnostic session and goal-probe contracts do not isolate arbitrary model source. Never remove their input restrictions or expose them to unreviewed native terms as a shortcut.

Production native proof input may be advertised only once its actual backend enforces the appropriate isolation: deny host secrets, network access and uncontrolled filesystem/process access; impose CPU, memory, time, output and concurrency bounds; use pinned trusted imports; enforce the accepted term/command boundary. Separate candidate generation from final verification, bind the exact elaborated statement to a trusted proof receipt, audit axioms, and reject incomplete proofs or unsupported assumptions. An isolated candidate process printing a success marker does not by itself certify a theorem. Fail closed if required isolation or verification is unavailable. Do not silently retry with host execution.

Use Lean's own parser/elaborator and Mathlib definitions instead of approximating mathematical semantics in Go. Prefer a constrained proposition interface over accepting arbitrary programs. The exact accepted syntax, proof mode and security guarantees must be established by the implemented contract and tests, not by this guide.

## Agent workflow (MCP)

1. Start with the user's natural-language question. Clarify only material mathematical ambiguities; select and disclose reasonable assumptions. Construct variables, parameters, examples and candidate propositions yourself. Do not ask the user to enter tool JSON or Lean code.
2. Call list_workflows, then describe_workflow for each intended capability. Read math-proof-catalog and math-catalog through their actual registered invocation format. Inspect schema, backend availability, examples and limits. Do not assume that a README or a newly proposed capability is implemented.
3. Prefer a native isolated proposition interface only if the live schema and backend explicitly advertise it. Otherwise use the supported bounded Equality adapter or a configured reviewed Goal. The general Go Proposition DSL is removed; if NativeEnabled is true, Proposition is a Lean string. Experimental native results stay unverified and cannot enter certified lemma composition or memory. If the target cannot be expressed, report the precise limitation; do not invent fields, bypass review or automatically expand the DSL.
4. Formalize the intended mathematical statement. Check its quantifiers, domain, assumptions and conclusion against the user's question. A successful math-formalize result is not a proof. If the service has only translated syntax, do not call it Lean-elaborated.
5. Use math-compute if the service actually registers it, and use math-memory and native premise discovery where available. Client-side absence of Lean, Lake or Sage does not establish server-side absence. Use exact finite computations as evidence, not as general theorems.
6. Validate the exact input using validate_input (ordinary tasks) or validate_graph (DAG). For an invalid_input error read the actual description and diagnostic; correct a concrete mismatch. Do not repeatedly guess field names or formats. If an error cannot be resolved, preserve the failed payload, capability, stage and structured error without secrets, and report the gap.
7. Submit using stable run IDs. Inspect get_status and get_result (data.value for ordinary tasks). For a dynamic research graph use create_graph, get_partial_result, append_nodes and seal_graph; use real persisted parent receipts. Inspect individual results rather than trusting overall graph completion. Respect graph and research budgets.
8. Prefer existing Mathlib premises before inventing a new proof method. Use the actual returned Goals/Premises and the registered continuation rules. Do not fabricate lemma names or parent receipts. Reuse verified hints as recipes to replay, not as proof of a different statement.
9. Continue with evidence-driven hypotheses and bounded proof/refutation attempts. If the goal or budget is exhausted, report the strongest established result and remaining unknowns. Do not loop indefinitely or claim a discovery solely because the agent produced a plausible argument.

## Evidence discipline

A valid proposition for which an allowed proof search does not produce a proof
is a normal inconclusive research result, not a failed execution. Return a
structured unknown outcome without proof evidence and let the agent choose
the next hypothesis or recipe. Distinguish rejected/ill-formed input,
inconclusive search, and infrastructure or verification failure. Never infer
a mathematical outcome from a Docker exit code, timeout, missing marker,
kernel rejection, replay mismatch, or cleanup failure. Backend readiness must
check the expected evidence, not merely a successful function return.

For a resident service, separate transport/authentication and isolation
readiness from ordinary proof health. An inconclusive or failed ordinary
smoke task must never be promoted to proof or tear down a healthy runtime.
Report degraded backend health and retain per-run evidence. Authentication,
protocol and required isolation failures remain fail-closed; native replay
must pass its explicit acceptance gate before publication. Do not classify
contradictory or malformed proof receipts as ordinary inconclusive outcomes.


Keep distinct: proposed conjecture; translated statement; elaborated statement; exact finite experiment; counterexample evidence; informal proof; unsuccessful proof attempt; certified Lean proof; certified Lean refutation. The final two require actual verification of the exact statement or its negation under the enforced axiom policy. A proof of a simplified surrogate does not establish the original conjecture. Failure to prove is unknown, not false; a rejected input is not a mathematical counterexample. Distinguish existing theorems from genuinely novel results.

Check actual end-to-end MCP behavior and a real Lean backend when changing proof boundaries. Include representative existing Mathlib types, a quantified statement, a refutation, rejected unsafe inputs, timeouts and missing-isolation behavior. Unit tests and mocked receipts are useful regressions but do not establish backend readiness. Report the actual commit, tests, and limitations.

## Example research goal

A user may ask whether doubling on a finite cyclic subgroup is invertible. The agent should discover and use existing Mathlib definitions of additive groups, subgroups, point orders and function properties; it should not demand that the user supply mathematical data. It may use small finite examples to check conjectures and then seek the general theorem. Preserve the distinction between a cyclic subgroup and the orbit of a particular point under doubling. A true group identity alone does not establish a new result about a particular curve.

This example illustrates routing; do not hard-code a separate engine or a fixed theorem for it.

The operator-opt-in local native advisory mode is not production certification. It may expose only unverified results, with the isolated backend preflight and live schema enabled; never treat a matched replay as a certified proof. Native DAG dependencies currently enforce ordering, not certified proof composition. Do not expose the experimental mode via the deployment tunnel.

Reuse plugins/executor.NewDockerWithLimits for short isolated Lean runs; do not introduce another container lifecycle or process supervisor. Keep Harness optional at the agent decision layer: external MCP agents already own their model loop; internal agents may reuse harness.Build. Keep DAG/Search and Lean proof verification separate from the agent loop. No nesting of competing loops or promotion of advisory proof output.

For an internal model-controlled research run, use the opt-in math-discovery -agent-topic entrypoint: harness.Build owns the bounded decision loop, existing modelJSON owns provider calls, and the existing loopback service owns sealed math-research graphs. Do not create a second graph scheduler or proof service. Keep the existing Search strategy for structured parallel candidate exploration. Resume only with the same pinned service deployment/storage; a timeout while reading a graph is not cancellation. Model summaries are unverified even if some underlying receipts certify their own exact propositions.

For a local autonomous agent over a registered DAG, reuse harness.RunService and service.RunSealedGraph instead of implementing application-level polling, graph identity, context limits or service discovery. The application retains its domain prompt, model transport choice, research budget and evidence policy. A workflow version change does not authorize deleting existing checkpoints.
