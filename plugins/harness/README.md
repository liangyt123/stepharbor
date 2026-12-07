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

The migrated [agent-harness example](../../examples/agent-harness/README.md)
uses the same plan name/version, step names, serialized fields and tool keys.
The mock model and SQL/Redis mock-effect receipts remain example-owned.
Existing scenario tests cover approval, denial, unknown tools, budget,
timeouts, duplicate receipts and restart. Compatibility and regression
acceptance require real CI verification.

## External plugins

See [Harness design](../../docs/HARNESS-DESIGN.md) and the optional
[DeepSeek integration probe](deepseek/INTEGRATION.md). The probe mounts an
actual upstream MCP client and uses the guarded tool pipeline (CI passed at
e8bda016). The optional deepseek Go package also implements a read-only native
workspace dependency query through a local Node host; new CI acceptance is
pending. Arbitrary native plugin loading, real model provider, full session/context
management, sandbox and automatic budget metering are not implemented.
The root Go module has no Node dependency.
