# AI Agent Harness

**[View generated architecture online](https://liangyt123.github.io/stepharbor/architecture-agent-harness.html)** · [All example architectures](https://liangyt123.github.io/stepharbor/architectures.html)

Regenerate locally from the repository root: `python3 scripts/generate-example-architecture.py --example agent-harness`. Open the generated local file `architecture/architecture.html` in a browser. The online preview reflects the latest successfully deployed main build; local generation reflects your current checkout.

[简体中文](README.zh-CN.md) · [Examples](../README.md) · [Harness plugin](../../plugins/harness/README.md)

## Start here: one command

From the repository root, with Go 1.25+, CGO, a C compiler, Bash and Python 3
(Linux/WSL recommended):

```sh
bash examples/agent-harness/demo.sh yes "Research Go worker scheduling"
bash examples/agent-harness/demo.sh no
```

The demo builds once per run, initializes an isolated temporary SQLite database,
submits a mock research task, stops the worker at its approval request,
delivers the selected mock decision in a fresh application, then starts
another application to await and print the persisted result. Approval yields `completed` with two tool outputs;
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
actual CLI uses the same typed application API: Open, Bind, Start, Submit,
Signal, Await and Close. No direct queue or worker operation remains.

## How it works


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

Use a fresh database (default agent-v2.db). Set the same AGENT_DB path in
both terminals and complete initial schema setup before starting concurrent
commands. Every command starts a bound application and may process pending
jobs. The approval log can appear during enqueue or serve; its job field is
a physical ID, while CLI commands always use your logical ID.

```sh
go run ./examples/agent-harness enqueue demo-1 "Research Go worker scheduling"
go run ./examples/agent-harness serve
```

In the second terminal, use the callback key printed for your task:

```sh
go run ./examples/agent-harness approve demo-1 YOUR_KEY yes
go run ./examples/agent-harness result demo-1
```

Wait for the terminal result. Stop/restart serve with the same database to
resume. Use a fresh ID for each new task; reconcile an ambiguous submission
with its original ID. Version 2 uses scoped Handle job IDs and the default
queue tables; it does not resume legacy raw-ID tasks. Existing databases
are not deleted or migrated. The mock SQL receipt remains application-owned.
Production DDL belongs to a separate migration step. This is a trusted local
CLI, not an authenticated service.

## Verify behavior

```sh
go test -v -run TestAgentHarnessScenario ./examples/agent-harness
STEPHARBOR_SCENARIO_LOAD=1 go test -v -run TestAgentHarnessScenario ./examples/agent-harness
```

Integration tests exercise approval, denial, timeout, restart, lost responses
and duplicate receipts on SQLite and configured PostgreSQL, MySQL and Redis.
A turn limit is not a token, money or physical model attempt budget.
