# Durable Agent Harness

This optional plugin composes a bounded agent loop into an existing
workflow.Plan. It owns no worker, scheduler, queue, session database or
external model client.

```go
plan, err := harness.Build(harness.Config{
    Name: "research-agent", Version: "1",
    Model: model, Tool: tool,
    Tools: map[string]bool{"lookup": false, "publish": true},
    Ask: requestApproval, ApprovalTimeout: 10*time.Minute,
})
```

Supply implementations of Model, Tool and ApprovalRequest. A model proposes
a single Action (Kind, Input); answer is reserved for the final response.
The explicit operator-controlled tool map is copied when the plan is built.
Unknown tools are blocked; true requires a durable approval event before
execution; false permits direct execution. The execution step independently
rechecks authorization. Keep policy and callbacks stable for a persisted
workflow version. Never admit untrusted serialized internal AgentState;
the application should initialize only Task and MaxTurns.

The existing workflow owns checkpointing, approval waits, retries and
recovery. Tool implementations must deduplicate the stable job/turn key
across retries and process restarts and reject conflicting input. A tool
transport failure is not proof that the effect did not occur. The plan
limits logical model turns (1–32) and task/action/output text (8192 bytes);
it does not bound all physical model attempts, tokens, spending or wall
clock time. Use the existing resource and budget contracts where needed.

The [agent-harness example](../../examples/agent-harness/README.md)
uses the typed application Handle for submission, approval and result reads.
Its version 2 plan intentionally uses new scoped job IDs and a new demo database;
legacy raw-ID jobs are not migrated.
The mock model and SQL/Redis mock-effect receipts remain example-owned.
Existing scenario tests cover approval, denial, unknown tools, budget,
timeouts, duplicate receipts and restart. Compatibility and regression
acceptance require real CI verification.

## External plugins

See [Harness design](../../docs/HARNESS-DESIGN.md) and the optional
[DeepSeek integration probe](deepseek/INTEGRATION.md). The probe mounts an
actual upstream MCP client and uses the guarded tool pipeline. Both the client
probe and the original native workspace adapter passed CI at 8e3eba2.
The optional deepseek Go package now exposes one configuration-driven Host
for explicitly pinned, reviewed read-only tool profiles; the two-plugin
integration passed at bfabda39. Full DeepSeek profile/Agent loading, real model provider, shared
session/context management and automatic budget metering are not implemented.
An experimental network-disabled Docker host uses executor.NewDocker;
OpenTrusted is explicitly unsandboxed. See the integration guide. The root Go module has no Node dependency.

## Registered DAG agent adapter

RunService(ctx, ServiceConfig, id, task, turns, resume) composes the existing
Harness and application lifecycle with a registered loopback service DAG.
Provide Name, Version, Endpoint, Token, Capability, Prompt, App (the agent
storage/runtime config), and Generate (an existing structured model call).
The operator selects one DAG; model actions cannot select another service or
capability. Each action contains one to three independent job values conforming to the registered node schema, capped
by the discovered descriptor. Model context is bounded, and oversized tool
results explicitly reference the persisted graph instead of truncating JSON.
The read-evidence action accepts a JSON string with an earlier tool Turn and
Offset (start at 0, then use NextOffset). It returns at most 1024 bytes of the
canonical graph JSON, with UTF-8 boundaries preserved, explicit Done and
NextOffset. Reads use the current agent's stable job/turn key and pinned
service binding, never a model-supplied run ID. No separate evidence store or
scheduler is introduced. Each read consumes an ordinary logical tool turn;
the overall model context limit and service response size limit still apply.
Large graphs may not fit the agent's remaining turn/context budget. The
experimental agent version changes; retain old databases and use a new run ID.
The service owns input validation, graph admission and scheduling; Harness
owns decisions and checkpointing. The adapter does not confer approval to
arbitrary side-effecting services: select only operator-authorized repeatable
research tools. Use a separate agent database/runtime from the math service.

The shared service.RunSealedGraph client accepts a discovered DAG descriptor,
uses a stable key within a capability, and derives node IDs from the JSON input
batch. It pins the descriptor's binding_id on every status, submit and result
request, rejects a changed binding or mismatched sealed graph, and retrieves
terminal results. The caller must provide a deadline;
waiting does not cancel remote work. A validation fault is separate from a
terminal graph receipt. Do not treat graph completion as success of all nodes.
Service.ReadSealedGraph shares the same stable graph identity and reads only
the terminal receipt. The existing wire.Call[T] transport decodes directly
into typed responses; Client.Call remains compatible with any-valued callers.

Version must cover model settings. The discovered descriptor (including its
binding_id), endpoint, task and turn count are incorporated into the workflow
version. The binding ID is derived from the registered handle's existing
version-scoped identity, not an independently configured version string.
Service requests without binding_id remain supported for existing clients;
this Harness adapter requires it. Deployments must still version changes to
execution semantics and retain the original durable service storage: replacing
storage while keeping the same binding version is not detected. The adapter
uses a new workflow version; old experimental agent checkpoints are preserved
but are not resumed through the new version. See math-discovery
for the actual application and recovery test.
