# Lean adapter

Optional serial, single-document Lean language-server session for a prepared
local Lean project. The client owns RPC framing, document version matching,
bounded message sizes, process lifecycle, and cancellation. It does not
install Lean, schedule proof work, interpret proof correctness, or certify
theorems. Use the pinned Lean version supporting
`textDocument/waitForDiagnostics` (verified against v4.24.0 source; real
integration testing is still required).

```go
session := lean.OpenSession(ctx, project, lakeExecutable)
if session != nil {
    defer session.Close()
    diagnostics, err := session.Diagnostics(ctx, trustedSource)
    // Interpret diagnostics according to the application's verification policy.
}
```

Calls must be serial. Only use trusted source in a trusted local project;
this is not a sandbox for generated code. A failed request closes the
session. The math-discovery example uses it as an opt-in advisory layer
and independently rechecks all successful proofs.

`OpenProject` fingerprints a prepared Lake project's toolchain, manifest and TOML configuration. `Project.Check` executes trusted Lean source in an independent process with a deadline, warning-as-error and bounded diagnostics. Neither method certifies a theorem or provides a sandbox; the application retains proof/axiom validation.

Project.ProbeGoal executes a trusted embedded Lean tactic that reads a single
live metavariable and abstracts its local context using mkForallFVars. It
returns a bounded closed proposition rendering (not a serialized Expr or proof).
The caller must use trusted header and unfinished theorem source, treat the
rendering as advisory, and separately verify the original theorem. No model
source is accepted. Opt-in core Lean test: STEPHARBOR_LEAN_NATIVE=1 go test
-run TestNativeGoalProbe -v ./plugins/lean (pinned Lean v4.24.0).

## Experimental native proposition elaboration

The opt-in experimental runner in examples/math-discovery/scripts/native_lean.py
uses native_probe.lean to parse a single Lean term as data and elaborate it
as a closed proposition inside an operator-built, read-only, network-disabled
Docker container. It is not a replacement for Project.Check or a proof verifier;
its output is advisory and always unverified. It must not issue production proof receipts. The explicit local experimental
MCP path uses NativeInput and Native.Run with the existing application DAG;
production verification and public exposure remain gated. See the math-discovery example documentation.

The experimental proof path uses fixed Mathlib tactics, checks the generated
proof with Lean's declaration checker and audits axioms. A fresh isolated
process re-elaborates the original statement and candidate proof term; a
pretty-rendering and axiom mismatch fails. The replay is still advisory, not
a canonical kernel-expression identity or production certification boundary.

The experimental proof check snapshots the imported Lean environment before
any input is elaborated and invokes Environment.addDeclCore with kernel
checking enabled on that original environment. Additional declarations
created during elaboration are not replayed. Formalization and proof share
one term parser. This reduces the dependency trust surface but does not
establish a security boundary against arbitrary elaborator execution; the
whole process must remain isolated and results remain unverified.

Native execution uses an empty temporary Docker client config, a minimal
client environment and no persistent container log driver. The integration
suite checks the actual non-root identity, effective capabilities, no-new-
privileges flag, absence of the Docker socket and proxy variables, read-only
project directory and absence of IPv4 routes. These are acceptance checks,
not a claim that Docker provides complete isolation against every threat.

The experimental native message adapter consumes Lean 4.24's plain
informational output, with an exact marker prefix and one JSON object.
Warnings and errors with location prefixes are not accepted as receipts.
Both elaboration and proof paths reuse this decoder; successful parsing
remains advisory, not independent evidence of proof correctness.

The Go Native adapter binds the operator-selected image, runner and probe hashes to workflow identity. It accepts a proposition as stdin, validates advisory status, input digest and replay fields, and uses the application's existing Lean resource lane. No trusted Project.Check fallback is permitted. Native results are not certified parent lemmas or proof-memory entries.
