# Durable Harness design / 持久化 Harness 设计

Status: native harness extraction, upstream MCP probe and original workspace adapter passed CI at 8e3eba2. The generalized read-only tool profile Host has been implemented; new exact-head acceptance is pending. Full DeepSeek Agent/profile compatibility remains unimplemented.

## Ownership

The existing agent-harness example already implements a bounded model/tool loop,
durable approval and stable tool receipt keys using workflow.Plan. Its reusable behavior now lives in plugins/harness and the example uses that plan rather than
introducing another worker, scheduler, state store or agent loop. Preserve its
checkpoint and tool receipt identities unless a versioned migration is needed.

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

[DeepSeek compatibility probe](../plugins/harness/deepseek/INTEGRATION.md) mounts the pinned upstream Cordis native tool runtime and official MCP client against the existing disposable StepHarbor service. The restricted standalone adapter uses the public batch execution pipeline. A single optional Go Host now reads an operator-owned JSON profile and mounts explicitly installed version-pinned packages in a one-shot Node host. The prior workspace-only adapter has been replaced, not retained as a fallback. The new integration case invokes the upstream workspace dependency tool and the MCP client workflow-list tool through the same persisted harness. Exact-head acceptance is pending. The experimental catalog entry describes only reviewed repeatable read-only profiles, not general compatibility.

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
