# AI Agent Harness

[简体中文](README.zh-CN.md) · [Examples](../README.md) · [Harness plugin](../../plugins/harness/README.md)

## Start here: one command

From the repository root, with Go 1.24+, CGO, a C compiler, Bash and Python 3
(Linux/WSL recommended):

```sh
bash examples/agent-harness/demo.sh yes "Research Go worker scheduling"
bash examples/agent-harness/demo.sh no
```

The demo builds once per run, initializes an isolated temporary SQLite database,
submits a mock research task, stops the worker at its approval request,
delivers the selected mock decision, restarts the worker, and prints the
persisted result. Approval yields `completed` with two tool outputs;
denial yields `denied` with one output. The script verifies both outcomes
and cleans up its temporary data. It never publishes to a real service,
uses your existing AGENT_DB, or requires a model API key. CI runs the same
script; there is no separate demo implementation.

## Minimal application API

For a one-shot task, use the existing
[harness.Build](../../plugins/harness/README.md) and
[stepharbor.RunFlow](../../docs/APPLICATION.md) APIs.

```go
plan, err := harness.Build(harness.Config{
    Name: "research", Version: "1",
    Model: model, Tool: tool,
    Tools: map[string]bool{"lookup": false},
    Ask: requestApproval, ApprovalTimeout: time.Minute,
})
if err != nil {
    return err
}
result, err := stepharbor.RunFlow(ctx, config, plan, id,
    harness.AgentState{Task: task, MaxTurns: 8})
```

This is a composition fragment, not a standalone executable. Supply your
model, tool implementation, approval callback and storage configuration.
The model must select only lookup or answer in this read-only example.
The runtime owns the loop, checkpoints, scheduling and recovery. The
existing cross-process demo below deliberately exercises a separate,
explicit approval delivery interface.

## How it works

```mermaid
flowchart TD
  A[Model] --> B{Action}
  B -->|Lookup| D[Tool]
  B -->|Publish| C[Durable approval]
  C -->|Approved| D
  C -->|Denied or timeout| E[Stop]
  D --> A
  B -->|Answer or limit| E
```

The reusable harness owns the action policy, bounded logical turns and
approval waits. The example supplies a deterministic mock model and
SQL/Redis-backed tool receipts. Receipts are the entire mock effect, not
proof of exactly-once execution for arbitrary external APIs.

## External plugins (optional)

The same harness.Tool boundary accepts the verified DeepSeek read-only Host.
See [configuration and real integration tests](../../plugins/harness/deepseek/INTEGRATION.md).
No dedicated Go adapter is needed for each reviewed compatible plugin.
A real LLM-driven example and full session/context integration are not yet
implemented; the default demo remains deterministic.

## Advanced: operate and restart manually

Use one new database for this exercise. Set the same AGENT_DB path in both
terminals, and initialize the database by submitting before starting serve.

```sh
go run ./examples/agent-harness enqueue demo-1 "Research Go worker scheduling"
go run ./examples/agent-harness serve
```

In the second terminal, use the callback key printed by serve:

```sh
go run ./examples/agent-harness approve demo-1 YOUR_KEY yes
go run ./examples/agent-harness result demo-1
```

Wait for the terminal result. Stop/restart serve with the same database to
resume. Use a fresh ID for each new task; reconcile an ambiguous submission
with its original ID. The trusted local CLI preserves raw task IDs,
queue tables and tool receipt identities; do not replace it with an
application handle that hashes physical IDs without a migration.
Initialize schema in one process before starting others; production DDL
belongs to a separate migration step. This is not an authenticated service.

## Verify behavior

```sh
go test -v -run TestAgentHarnessScenario ./examples/agent-harness
STEPHARBOR_SCENARIO_LOAD=1 go test -v -run TestAgentHarnessScenario ./examples/agent-harness
```

Integration tests exercise approval, denial, timeout, restart, lost responses
and duplicate receipts on SQLite and configured PostgreSQL, MySQL and Redis.
A turn limit is not a token, money or physical model attempt budget.
