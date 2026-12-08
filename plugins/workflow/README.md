# Data-driven workflows

The workflow plugin stores immutable workflow definitions as JSON data and
compiles them into the existing typed StepHarbor DAG. It does not add another
scheduler, worker pool, or execution engine.

## Responsibilities

- `Definition` is versioned declarative data: node IDs, registered capability
  references, JSON inputs, and dependencies.
- `Compile` validates limits, IDs, input objects, uniqueness, and topological
  ordering, then creates typed `dag.Node[Invocation]` values.
- `Registry` contains only application-registered Go handlers. Definitions
  cannot name Go functions, import packages, or execute source code.
- `BindDAG` creates one generic child plan and binds it through the existing
  `stepharbor.BindDAG` runtime.
- `FileStore` stores immutable ID/version pairs. Publish a change as a new
  version; never overwrite a definition used by a running graph.

A binding snapshots the capability registry. The effective StepHarbor binding
version includes a digest of capability names, versions, and input schemas.
Bump a capability version whenever its behavior changes. Existing graph runs
remain pinned to the original binding and definition digest.

## Application setup

Register trusted handlers before binding the generic graph:

```go
registry := workflow.NewRegistry()
err := registry.Register(workflow.Capability{
    Name: "game.design",
    Version: "1",
    Description: "Create a validated game design document.",
    InputSchema: json.RawMessage(`{"type":"object"}`),
    Validate: validateGameDesignInput,
    Execute: executeGameDesign,
})
if err != nil { return err }

binding, err := workflow.BindDAG(
    app, record.RecordOptions{}, "workflow-runtime", "1",
    dag.Limits{MaxNodes: 100, MaxParallel: 8}, registry,
)
if err != nil { return err }

descriptor := service.Descriptor{
    Name: "workflow-runtime",
    Description: "Execute registered, version-pinned workflow capabilities.",
    InputSchema: binding.InputSchema(),
    MaxNodes: binding.Limits.MaxNodes,
    MaxParallel: binding.Limits.MaxParallel,
}
if err := service.RegisterGraph(serviceRegistry, descriptor,
    binding.Handle, binding.ValidateInvocation); err != nil {
    return err
}
```

The application owns handlers, validators, service registration, storage and
process lifecycle. `InputSchema` publishes the pinned capability catalog to
MCP clients. The runtime validator remains authoritative.

## Definition data

```json
{
  "id": "game-production",
  "version": "1",
  "description": "Create a small 2D game from a theme.",
  "nodes": [
    {
      "id": "design",
      "capability": "game.design",
      "capability_version": "1",
      "input": {"theme": "space cat adventure"}
    },
    {
      "id": "project",
      "capability": "game.project.create",
      "capability_version": "1",
      "input": {"engine": "godot"},
      "depends_on": ["design"]
    }
  ]
}
```

Nodes are declared in topological order. A node receives the outputs of its
declared parents in dependency order. Inputs and outputs are bounded JSON
objects. Version 1 intentionally supports dependency graphs only; conditional
expressions, arbitrary code, and dynamic package loading are not part of the
definition language.

## Compile and run

```go
compiled, err := binding.Compile(definition)
if err != nil { return err }
result, err := binding.Handle.Run(ctx, "game-run-001", compiled.Nodes)
```

The MCP bridge exposes definition tools when its definition store is enabled:
save, list, get, compile, validate and submit. Submission first validates the
compiled graph through the registered StepHarbor service, then submits it with
the descriptor's pinned binding ID. Use the ordinary status, partial-result,
result and cancel tools to observe the run.

The MCP bridge stores definitions under `STEPHARBOR_WORKFLOW_DIR`, defaulting
to the user's config directory at `stepharbor/workflows`, falling back to
`<temp-dir>/stepharbor/workflows` when no OS config directory is available.
Set `STEPHARBOR_WORKFLOW_DIR` explicitly when definitions must survive
process restarts. Saving an existing ID/version is rejected; use a new version.

## Boundaries

- Capability implementations are trusted application code registered before
  workers start. Workflow data cannot install packages or execute arbitrary code.
- Capability input schemas are descriptive; the registered Go validator is
  authoritative.
- Capability version strings are operator-managed pins, not hashes of
  function bodies. Bump them when behavior changes.
- DAG execution is at-least-once. External effects still require idempotency.
- The definition store is local to the MCP bridge process and separate from
  application DAG persistence. Back up both stores independently.
