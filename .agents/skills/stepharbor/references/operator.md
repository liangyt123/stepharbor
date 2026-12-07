# Operator reference

A local service must already be running, configured by its operator. Obtain its loopback address and token through an approved secret mechanism, not a chat transcript. Never echo the token or put it in request files.

CLI: stepharbor call request.json (or stdin). Request fields: operation, capability, run_id, input, nodes, reason. Each node has id, input and optional depends_on. Operations: list, describe, validate, submit, create, append, seal, status, result, cancel. First list capabilities, then describe the selected name. Validate checks a proposed new graph without persisting it; append rechecks existing topology in storage. Submit seals immediately; create opens a graph. Result is nonblocking and returns not_ready until sealed and terminal. Inspect response.error.code and response.data, not just exit status.

Example request:
```json
{"operation":"submit","capability":"sum","run_id":"diamond-001","nodes":[{"id":"a","input":1},{"id":"b","input":2,"depends_on":["a"]},{"id":"c","input":3,"depends_on":["a"]},{"id":"d","input":4,"depends_on":["b","c"]}]}
```

The bundled sum capability is a demonstration, not an arbitrary computation executor. Other capabilities must be registered by application developers.

## MCP

If the stdio or authenticated Streamable HTTP adapter is configured, prefer list_workflows, describe_workflow, validate_graph, submit_workflow, create_graph, append_nodes, seal_graph, get_status, get_result and cancel_run. They map to the same service operations. Inspect both isError and structured content. The adapter is a client of the running local service, not a scheduler.

For ordinary Task/Workflow/Search/Tree/FanOut capabilities use input instead of nodes, and MCP validate_input / submit_run. Use the same status, result, cancel tools. Describe returns kind and allowed operations; never assume every capability is a DAG. A successful ordinary result has data.value.

The local installer in scripts/install-ai.sh creates a private token file and wrappers. Use the generated client-specific configuration fragments after review; do not overwrite an existing client configuration. Keep the independently launched service running.

For an open DAG, get_partial_result (wire operation partial_result) reads the current snapshot and only persisted successful node outputs without waiting or sealing. Use it before appending evidence-driven nodes. The final get_result contract is unchanged: seal and wait for terminal status.

Math service: follow the [mathematical research reference](math-research.md). Discover live capabilities with list_workflows and describe_workflow, then read math-proof-catalog. Prefer a registered isolated native Lean capability when explicitly enabled; otherwise use the supported typed inputs, not invented native fields. The agent constructs data and propositions from the user's research goal. Submit initial math-prove or math-refute, inspect Goals and Premises; for a continuation create math-research and append a one-action extension depending on the unfinished parent. Use math-memory for advisory previously verified initial recipes. Do not submit fabricated receipts or arbitrary code. Respect operator-set graph limits.

For recursive math proofs, discover ReviewedGoals in math-proof-catalog. Select a reviewed Goal or typed Equality, prove it, then append a math-research node with Path=combine and dependencies on the certified positive lemma nodes. The service replays complete proofs and verifies the new target. Depth, source, graph and resource limits remain enforced. A failed composition is not a refutation.

For one supported native Lean goal, an unfinished proof may expose LocalLemma. Append a prove node with LocalGoal=true and an initial path, depending only on that unfinished node. After proof succeeds append close-context targeting the original proposition with both nodes as parents. The server rechecks the complete original proof.


## Remote MCP

Use the same MCP bridge in HTTP mode for explicitly authorized server-to-server clients. Follow [MCP deployment instructions](../../../../plugins/mcp/README.md) for separate remote and internal tokens, loopback listener, TLS proxy, limits and the single-operator trust boundary. The remote endpoint does not provide OAuth or tenant isolation. Do not send secrets through chat, bypass authorization, or infer that a particular external AI client supports static bearer authentication.

For Cloudflare Tunnel hosting, follow the MCP README's dedicated named tunnel setup and use `python3 scripts/deploy-cloudflare.py`. The deployment script preserves the existing authenticated bridge; it does not implement Cloudflare authentication or run the backend. Verify public tool discovery before research submission.

For OAuth-capable remote clients, see the [Cloudflare Worker deployment](../../../../deploy/cloudflare/oauth/README.md). Only the configured GitHub numeric user ID may grant full operator access. Use the public OAuth endpoint; the origin and internal execution tokens remain distinct. Never assume multi-tenant isolation or verified ChatGPT eligibility.

When NativeEnabled is true in math-proof-catalog, Proposition is a native Lean string; use the advertised NativeRecipes. Native results remain unverified, and cannot be used by combine, close-context or math-memory. Use existing math-research for ordering independent native attempts. Do not invent native certified proof operations.
