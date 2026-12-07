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

On Linux (including WSL), each `Project.Check` starts Lake in a dedicated process group. Context cancellation or proof deadline kills that group while the command is running, including Lean children that remain in the group. This does not change the existing graceful worker drain or durable recovery policy. Other platforms retain the standard direct-process cancellation behavior. The LSP session also uses the Linux process group for cancellation and forced close. Detached descendants and abrupt host/service death have separate lifecycle limitations; process-group cancellation is not a sandbox or a general orphan reconciler.

Project.ProbeGoal executes a trusted embedded Lean tactic that reads a single
live metavariable and abstracts its local context using mkForallFVars. It
returns a bounded closed proposition rendering (not a serialized Expr or proof).
The caller must use trusted header and unfinished theorem source, treat the
rendering as advisory, and separately verify the original theorem. No model
source is accepted. Opt-in core Lean test: STEPHARBOR_LEAN_NATIVE=1 go test
-run TestNativeGoalProbe -v ./plugins/lean (pinned Lean v4.24.0).

## Experimental native proposition elaboration

Use the package function OpenNative(image) with a trusted operator-built immutable
local image. Native.Run accepts a bounded native Lean proposition and a fixed
recipe. The embedded native_probe.lean uses Lean's parser and elaborator.
A second isolated execution re-elaborates the original proposition and
candidate proof term, checks the declaration against the original imported
environment, and audits allowed axioms. Replay matches pretty-printed targets
and axioms; it is advisory, not a canonical kernel expression identity or
production proof certificate.

Both invocations reuse executor.NewDockerWithLimits and its isolation, daemon
checks, bounded streams, cancellation and cleanup. The fixed Lean profile
allocates 4096 MiB RAM, two CPUs, 128 PIDs, 64 MiB tmpfs and 90 seconds per
invocation. No agent-controlled execution flags, trusted Project.Check fallback,
host Python supervisor or second Docker lifecycle. The image, embedded probe,
command and executor version identify the workflow backend. Existing Lean
resource admission is reused. Native results must not enter certified proof
composition or proof memory. Public deployment remains gated.

The opt-in real test uses the prepared Mathlib image:
`STEPHARBOR_NATIVE_LEAN_IMAGE="$IMAGE" go test -count=1 -timeout=10m ./plugins/lean -run '^TestNativeExecutorIntegration$' -v`.
See the math-discovery example for image construction and MCP setup.

The native advisory search can return `Status=unknown`, `ProofStatus=unverified` when an allowed fixed tactic cannot produce a proof of an elaborated target. No replay or proof hash is emitted in that case. Invalid input, kernel/replay failures and executor errors remain errors; no Docker exit-code heuristic classifies a mathematical result. Startup checks require successful formalization and matched replay. The updated Lean protocol requires real backend verification.

## MCP advisory environment cache

The math-discovery service can opt into one prewarmed serial diagnostic Session
using `plugins/cache.Reader` with its managed Release policy for exclusive borrowing and disposal, and the existing Lean execution lane. The CLI's optional session uses the same path. The operator can send SIGHUP to the math
service PID logged at startup to delete the cached session and rebuild it.
The operator must restart the service after changing the project configuration;
its identity covers lean-toolchain, lake-manifest.json and lakefile.toml, not
arbitrary dependency file modifications. Keep the project immutable while
serving requests. The cache is not a proof receipt cache, and every successful
proof still requires the independent Project.Check and axiom audit. If advisory
preload or diagnostics fail, the existing independent check remains available.
