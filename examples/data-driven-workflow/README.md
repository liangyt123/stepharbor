# Data-driven workflow service

**[View generated architecture online](https://liangyt123.github.io/stepharbor/architecture-data-driven-workflow.html)** · [All example architectures](https://liangyt123.github.io/stepharbor/architectures.html)

Regenerate locally from the repository root: `python3 scripts/generate-example-architecture.py --example data-driven-workflow`. Open the generated local file `architecture/architecture.html` in a browser. The online preview reflects the latest successfully deployed main build; local generation reflects your current checkout.

[简体中文](README.zh-CN.md)

This example is a small application that exposes one generic, durable DAG
binding. The application owns the trusted Go handlers; workflow definitions
are JSON data that reference registered capability names and versions.

## Start the application

From the repository root (Go 1.25+, CGO and a C compiler for SQLite):

```sh
export STEPHARBOR_TOKEN="$(openssl rand -hex 32)"
go run ./examples/data-driven-workflow
```

The service listens on `127.0.0.1:8787`. Set `WORKFLOW_APP_DIR` to change
the SQLite data directory. The token is required and must also be supplied
to the MCP bridge. Keep it private.

## Connect the MCP bridge

In another shell, export the same `STEPHARBOR_TOKEN` and run:

```sh
cd plugins/mcp
STEPHARBOR_URL=http://127.0.0.1:8787 go run .
```

The bridge uses stdio by default. Configure it as an MCP stdio server in the
client. Its local definition store defaults to
`<user-config-dir>/stepharbor/workflows`; set `STEPHARBOR_WORKFLOW_DIR` to
choose another directory. If the process has no OS config directory, the
bridge falls back to `<temp-dir>/stepharbor/workflows`; use an explicit
directory for persistent deployments.

## Define and submit a workflow

Discover `workflow-runtime` with `list_workflows`, then call
`describe_workflow`. The input schema contains an
`x-step-harbor-capabilities` extension describing the registered capability
names, versions and input schemas.

Save this definition with `save_workflow_definition`:

```json
{
  "id": "addition",
  "version": "1",
  "description": "Add values across a three-node dependency chain",
  "nodes": [
    {
      "id": "seed",
      "capability": "math.add",
      "capability_version": "1",
      "input": {"value": 2}
    },
    {
      "id": "middle",
      "capability": "math.add",
      "capability_version": "1",
      "input": {"value": 3},
      "depends_on": ["seed"]
    },
    {
      "id": "final",
      "capability": "math.add",
      "capability_version": "1",
      "input": {"value": 5},
      "depends_on": ["middle"]
    }
  ]
}
```

Then use the MCP tools in this order:

1. `compile_workflow_definition` checks definition structure and previews
   the typed DAG nodes. It does not submit work.
2. `validate_workflow_definition` checks every invocation against the
   registered application capability.
3. `submit_workflow_definition` validates again and submits the graph with
   a caller-provided stable `run_id`.
4. `get_status`, `get_partial_result` and `get_result` inspect execution.

The final node returns `{"value":10}`. Use a new definition version for
changes; an existing ID/version is immutable. Use a new run ID for a new
execution. After an ambiguous submit response, reconcile the same run ID
rather than generating another one.

## Architecture and boundaries

- `plugins/workflow` validates definitions, snapshots the capability
  registry and compiles definitions into the existing typed StepHarbor DAG.
- `plugins/mcp` stores immutable definition versions and exposes
  save/list/get/compile/validate/submit tools.
- The application service remains authoritative for capability validation,
  graph admission, durable execution and result retrieval.
- The definition store belongs to the MCP bridge process; DAG checkpoints
  belong to the application storage. Back them up independently.
- Only application-registered Go handlers execute. Definitions cannot load
  packages, name arbitrary functions, or execute model-written source code.
- DAG execution is at-least-once. External effects in capability handlers
  must be idempotent and must use their own durable reconciliation boundary.
- Capability versions are operator-managed pins. Bump a version whenever
  handler behavior changes, then restart the application with the new binding.
- Version 1 supports dependency graphs in topological order. Conditional
  expressions and arbitrary dynamic code are intentionally out of scope.

The example uses synthetic arithmetic, local SQLite and a loopback-only
operator service. It is not a multi-tenant public API.
