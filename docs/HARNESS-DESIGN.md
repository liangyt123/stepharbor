# Durable Harness design / 持久化 Harness 设计

Status: native harness extraction, upstream MCP probe and generalized read-only tool profile Host passed all four workflows at bfabda39. Full DeepSeek Agent/profile compatibility remains unimplemented as a durable Executor. See the separate official SDK acceptance path below. The model/context design below is proposed, not shipped.

## Ownership

The existing agent-harness example already implements a bounded model/tool loop,
durable approval and stable tool receipt keys using workflow.Plan. Its reusable behavior now lives in plugins/harness and the example uses that plan rather than
introducing another worker, scheduler, state store or agent loop. The example now uses application Handle identities in plan version 2 and
an independent default database; no legacy raw-ID compatibility path is kept.

The harness owns tool selection policy, approval and logical turn boundaries.
The StepHarbor runtime owns leases, checkpoints, admission, retry and recovery.
Application-specific tool implementations retain their effect and idempotency
contracts. Reuse plugins/llm, knowledge, retrieval and src/budget as their
actual contracts permit; do not add mirror stores or speculative wrappers.

## DeepSeek interoperability

DeepSeek Harness plugins are TypeScript modules mounted in a Node.js Cordis
context. A Go import cannot run these modules or satisfy their injected
services. Keep DeepSeek dependencies optional and outside the root Go module.
Use an explicitly configured, version-pinned external host rather than copying
the upstream plugin inventory into StepHarbor.

Two directions must remain distinct:

1. DeepSeek -> StepHarbor: reuse the existing plugins/mcp server bridge and
   registered typed service capabilities. DeepSeek's existing MCP client
   registers remote tools in its own scoped registry. Do not implement another
   StepHarbor MCP server for this direction.
2. StepHarbor -> DeepSeek tools: an optional standalone Cordis host mounts
   operator-approved packages and their required services, exports selected
   tool schemas and invokes those tools through the upstream guarded execution
   pipeline. Use a narrow MCP or RPC boundary. Verify that the chosen upstream
   invocation API preserves tool guards, scope, approval and cancellation;
   never call raw execute callbacks to bypass policy. Do not assume upstream
   currently ships a general MCP exporter for arbitrary native plugins.

A complete external DeepSeek Agent can instead be a bounded external operation
with its own session identity; consider the existing plugins/executor contract
for durable submission and reconciliation. Do not nest two competing agent
loops for each turn or claim that two separate session stores share an atomic
transaction.

## Scope of compatibility

Start with one explicitly installed, harmless tool plugin and its real schema
and execution dependencies. Model, prompt, memory, session, agent-loop,
middleware and UI plugins are not automatically portable. Some can run only
inside an upstream Agent/Session or a particular host profile. A tool requiring
these services is unsupported until an actual guarded integration is verified.

No automatic npm install from model output, arbitrary tool invocation, secret
forwarding, silent privilege expansion or implicit retry of uncertain external
effects. Require a trusted operator configuration, bounded arguments/results,
stable execution identity, explicit approvals and a reconciliation rule.
A transport timeout does not prove that an external effect stopped.

## Implemented interoperability probe

[DeepSeek compatibility probe](../plugins/harness/deepseek/INTEGRATION.md) mounts the pinned upstream Cordis native tool runtime and official MCP client against the existing disposable StepHarbor service. The restricted standalone adapter uses the public batch execution pipeline. A single optional Go Host now reads an operator-owned JSON profile and mounts explicitly installed version-pinned packages in a one-shot Node host. The prior workspace-only adapter has been replaced, not retained as a fallback. The new integration case invokes the upstream workspace dependency tool and the MCP client workflow-list tool through the same persisted harness. The two-plugin integration passed at bfabda39 ([real compatibility run](https://github.com/liangyt123/stepharbor/actions/runs/47756234472)). The experimental catalog entry describes only reviewed repeatable read-only profiles, not general compatibility.

## Next increment: model and context contract (proposal)

### Concrete gaps

- `AgentState.History []string` retains only tool output. It cannot identify
  the originating tool, arguments or logical turn once Pending is cleared.
- `Model.Next(ctx, AgentState)` has no provider-native call correlation or
  tool schema contract. The current example uses a deterministic mock.
- `plugins/llm.ChatJSON` sends one user-role prompt, uses JSON object mode and
  has a fixed 4096 output-token limit. `ollama.GenerateJSON` uses the native
  generate envelope. Neither currently returns native tool calls or token
  usage. `GenerateJSON` already owns strict decoding, correction attempts
  and deadlines; do not duplicate it in Harness.
- `src/budget` is a durable explicit ledger, not automatic model billing.

### Implementation sequence

1. Replace the output-only history in the unreleased Harness contract with
   a bounded ordered transcript of committed tool actions and results.
   Store the logical turn, tool name, input and output together. Pending
   remains the authoritative in-flight action. Keep the existing workflow
   checkpoint as the sole owner of this state; do not introduce a separate
   session database. Change the plan version and use new run IDs for the
   incompatible serialized contract. Never delete existing v1 data.
   Migrate the example, multi-backend scenario tests and DeepSeek Host
   integration test together; no parallel legacy loop or duplicated history.

2. Build model context from the trusted operator instructions, current user
   task, configured tool descriptions/schemas and committed transcript.
   Preserve explicit role/provenance boundaries. Tool outputs and retrieved
   documents are untrusted data, never instructions or approval evidence.
   Limit individual items and total context size; reject oversize contexts
   initially rather than silently truncate an action/result pair. Introduce
   deterministic compaction only when a real case requires it. Do not call
   the model to summarize authorization state.

3. Reuse the existing LLM plugin for the first real model integration.
   Extend its provider contract only where necessary to preserve system,
   user and tool-message roles and expose usage. Keep the current typed
   structured-generation APIs for their existing consumers. A JSON action
   proposal is not native tool calling; label and test the two separately.
   Prefer actual provider tool schemas and call IDs for native tool calling,
   with exactly one accepted call per logical turn in this initial Harness.
   Validate names, arguments and the model response before admission.
   Do not allow a model to modify endpoints, credentials, policy or package
   references. No new HTTP client, retry engine or scheduler.

4. The native and external tool implementations both use the existing
   `harness.Tool` execution boundary. The DeepSeek Host already exposes
   `Describe(ctx)` for selected schemas. Snapshot discovered schemas and
   the operator policy during plan assembly; do not grant newly discovered
   tools at runtime. Approval and effect authorization remain in Harness
   and the executing provider, not in the model prompt.

5. Keep turn limits separate from physical model attempts and cumulative
   usage. First expose reliable provider usage and configurable output limits.
   Integrate `src/budget` only with stable attempt IDs and durable
   reserve/reconcile/settle semantics; every correction and retry needs
   accounting. Do not release ambiguous reservations after a timeout.
   Until that is implemented, document token/cost budgets as unsupported
   rather than infer them from prompt size or turn count.

### Acceptance and capability harvest

- Preserve restart, denial, approval timeout, unknown tool, duplicate
  receipt, and lost-response coverage on SQLite, PostgreSQL, MySQL and Redis.
- Use an HTTP protocol fixture through the actual LLM adapter and actual
  durable workflow. Assert role ordering, tool schema, action/result
  correlation, rejection of malformed/unauthorized proposals, context limits
  and cancellation. This verifies protocol behavior, not model intelligence.
- Add an opt-in local Ollama evaluation using an already installed model;
  never pull a model or send private data automatically. Test real provider
  behavior before claiming native tool calling compatibility.
- Reuse workflow for transcript state, LLM for model transport and output
  validation, Host for external tools, and budget for cumulative accounting.
  Keep mock-effect receipts in the example: they deliberately demonstrate
  the external service's own idempotency contract.
- Defer cross-run Session storage, vector memory, persistent Cordis sessions,
  arbitrary effect execution and sandboxing until concrete consumers and
  recovery contracts exist. None of these are required for a single
  persisted Agent run.

## Acceptance

- Existing agent-harness restart, approval, denial, timeout, lost-response and
  duplicate receipt checks still pass.
- Native harness works without Node.js or DeepSeek credentials.
- Real pinned DeepSeek host loads two configured plugin references, discovers
  their selected schemas and invokes them via the public guarded path; rejects
  unknown and unauthorized tools and invalid profiles.
- Verify failure, timeout, cancellation and ambiguous effects. Do not claim
  exactly-once behavior for non-idempotent external plugins.
- Existing MCP integration remains the sole StepHarbor exposure path.
- Add plugin manifest and regenerate the authoritative catalog only when the
  corresponding implementation exists. Label partial compatibility explicitly.

## Upstream references

- [Cordis tutorial](https://github.com/deepseek-ai/deepseek-harness/blob/master/docs/cordis-tutorial/index.md)
- [Services](https://github.com/deepseek-ai/deepseek-harness/blob/master/docs/user/develop/framework/service.md)
- [Tools and guarded execution](https://github.com/deepseek-ai/deepseek-harness/blob/master/packages/core/tools/README.md)
- [MCP client](https://github.com/deepseek-ai/deepseek-harness/blob/master/packages/mcp/mcp-client/README.md)
- [Headless execution](https://github.com/deepseek-ai/deepseek-harness/blob/master/packages/bundle/headless/README.md)

## Existing StepHarbor references

- [Agent harness example](../examples/agent-harness/README.md)
- [MCP bridge](../plugins/mcp/README.md)
- [External executor](../plugins/executor/README.md)
- [Cumulative budget](../src/budget/README.md)

## Experimental container boundary

The offline DeepSeek host can use the bounded local Docker runner in plugins/executor. The explicit trusted host remains for network MCP integration; no implicit fallback is allowed. This adds no scheduler or durable effect store. A production arbitrary-code service, stronger isolation, crash reconciliation and dependency locking remain separate acceptance work.

## Complete external Agent integration

Prefer the official SDK instead of rebuilding its complete profile host.
The [Agent SDK acceptance path](../plugins/harness/deepseek/agent/INTEGRATION.md)
uses the actual pinned runtime and tests cross-process Session restoration.
For durable agent-level orchestration, reuse executor.Spec, sqlledger and
artifact references; SDK prompt receipts are not caller-owned idempotency
keys and SDK process shutdown is not a per-execution cancellation contract.
No duplicate Agent loop or Session database should be introduced.
