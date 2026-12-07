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
