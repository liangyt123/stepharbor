# AI integration (local operator preview)

[简体中文](AI-INTEGRATION.zh-CN.md)

Skill, CLI and MCP adapters share one local execution service. The service wraps registered typed Handles and GraphHandles; no second task store or scheduler is created. A long-running service owns the worker lifecycle; callers may disconnect without cancelling accepted jobs.

## Coding agent capability discovery

From a trusted repository checkout, read [AGENTS.md](../AGENTS.md) and the
[StepHarbor Skill](../.agents/skills/stepharbor/SKILL.md) before changing code. Use native
agent discovery or explicit reads. For downstream teams follow the
[multi-repository best practices](DEVELOPMENT-WORKSPACE.md). Run capability
search and optional contributor-hook installation from the framework root:

```sh
python3 scripts/plugin_catalog.py --find 'HTTP JSON client'
python3 scripts/plugin_catalog.py --find 'DAG' --scope core
python3 scripts/plugin_catalog.py --find 'proof' --scope plugin
bash scripts/install-hooks.sh
```

The unified search uses [core responsibilities](../src/capabilities.json)
and the existing [plugin catalog](../plugins/catalog.json). Results link to
packages, source and documentation; verify actual API signatures and behavior
before using them. The Git hook checks the staged index, not agent reasoning.
This is development-time discovery; runtime MCP clients discover only registered
capabilities through list_workflows and describe_workflow, not every Go API.

## Run

From the repository root, build with Go 1.25+ and CGO:

```sh
go build -o stepharbor-cli ./cmd/stepharbor
export STEPHARBOR_TOKEN="$(openssl rand -hex 32)"
./stepharbor-cli serve -db agent.db
```

Use the same token in a separate terminal via a secure environment configuration. Default endpoint: http://127.0.0.1:8787. Set STEPHARBOR_URL for another literal loopback IP/port. Do not expose the token in logs, chat or shell arguments. Only a local single trust domain is supported.

```sh
printf '%s' '{"operation":"list"}' | ./stepharbor-cli call
printf '%s' '{"operation":"describe","capability":"sum"}' | ./stepharbor-cli call
./stepharbor-cli call examples/ai-integration/diamond.json
printf '%s' '{"operation":"status","capability":"sum","run_id":"diamond-001"}' | ./stepharbor-cli call
printf '%s' '{"operation":"result","capability":"sum","run_id":"diamond-001"}' | ./stepharbor-cli call
```

The result is available when sealed and terminal; inspect node states. On success d = 11. Reusing the ID returns already_exists. A request can fail after commit; reconcile the same ID. Result does not hold a worker or block waiting. The service is intentionally loopback-only, with one bearer token, bounded JSON requests and responses, and no arbitrary code execution. It is not a multi-tenant gateway.

Application developers register existing typed GraphHandles using service.RegisterGraph with an explicit input validator, descriptor schema and admission limits. The authoritative graph store still validates topology and budgets transactionally. JSON schema describes the input; Go decoding and the registered validator enforce it. RegisterHandle adapts existing Task, Workflow, Search, Tree and FanOut handles with one typed input. The descriptor lists supported operations. The bundled service exposes sum (DAG) and double (Task); other capabilities require explicit application registration. The CLI is a thin transport, not a code generator.

Copy the complete .agents/skills/stepharbor directory to the skill directory supported by the chosen coding agent. Installation is explicit, never a remote shell pipe. Keep the framework checkout and its revision available; resolve framework-relative source and catalog references against that checkout, not the installed Skill directory. See the multi-repository guide for coding-agent setup.

## MCP stdio adapter

Build the isolated MCP module with Go 1.25+:

```sh
(cd plugins/mcp && go build -o ../../stepharbor-mcp .)
```

Keep the local service running. Configure an MCP client to launch the absolute path to stepharbor-mcp using stdio and securely supply STEPHARBOR_TOKEN and optional STEPHARBOR_URL in its environment. Do not place the token in shared client configuration. The adapter forwards twelve named tools to the same operator service; it does not own workers or execute arbitrary code. Closing MCP leaves accepted graph work with the service. Remote MCP HTTP and multi-tenant authorization are not enabled.

## Ordinary capabilities

Use input instead of nodes for Task, Workflow, Search, Tree and FanOut. Use MCP validate_input / submit_run, then get_status / get_result / cancel_run. For example:

```json
{"operation":"submit","capability":"double","run_id":"double-001","input":21}
```

A successful result has data.value = 42. Failed or cancelled runs return structured faults; status includes the durable job metadata. Registration does not expose arbitrary code or a standalone retry endpoint. Search convergence remains a domain result, not merely a completed queue job.

## Local installer

Run from a trusted checked-out repository on a Unix-like host (Go 1.25+, a CGO C compiler, OpenSSL, Python 3):

```sh
bash scripts/install-ai.sh "$HOME/.local/share/stepharbor-ai"
"$HOME/.local/share/stepharbor-ai/stepharbor" serve
```

The installer builds both binaries, copies the skill, generates an operator token in a private file and provides wrappers that read the same token without putting it in MCP configuration. It refuses an existing installation directory and does not alter AI client configuration or start a service. Review the generated mcp-config.example.json and codex-config.example.toml, merge the appropriate entry into the client configuration, and explicitly install the copied skill into the client's supported skill directory. No remote shell pipe is required. Keep the service running separately. Other users of the same OS account are within the trust domain.

CI includes a real installed service and stdio SDK client smoke test, including a restarted MCP process, graph append/seal, duplicate ordinary task admission and CLI result reconciliation. This is a deterministic integration test, not an LLM reasoning benchmark.

## Optional real model evaluation

Start local Ollama on 127.0.0.1:11434 and install a tool-capable local model yourself (for example qwen3:8b if suitable for your hardware). Then run:

```sh
STEPHARBOR_EVAL_MODEL=qwen3:8b bash .github/scripts/ai-smoke.sh
```

The script builds a fresh private installation and disposable SQLite service. After the deterministic smoke test, the optional evaluator loads the actual Skill and operator reference, discovers MCP tool schemas and passes them to Ollama's chat tool-calling API. The model chooses calls; no scripted repair or fallback supplies a missing result. The evaluator checks discovery, validation, open graph creation, append, seal, status, persisted topology, node states and values, and a matching final JSON answer. Limits: 20 model rounds, 32 tool calls, five-minute context; only the disposable sum capability and one run ID are allowed. It never downloads models or enables arbitrary tools. Use only a local model and no private data. A failed model score is not by itself a runtime failure. The default CI does not run a model; no model score has yet been measured. See https://docs.ollama.com/capabilities/tool-calling for the protocol.

Each attempted fixture emits one compact `EVAL_RESULT` JSON line in the verbose test log. The prompt comes from the Skill and operator reference next to the installed MCP wrapper. `pass_clean` requires all four distinct persisted node IDs to succeed, the correct final answer and no rejected tool calls; `pass_after_rejection` records eventual success after an actionable tool rejection. Normal not-ready result polls after sealing do not count as rejections. `mismatch`, `outside_fixture` and `budget_exhausted` are unsuccessful attempts. Infrastructure/unknown failures are `unscored`; a skipped model is not an attempt. Rounds, requested tool calls, rejected calls, ordinary not-ready polls and elapsed milliseconds refer to this fixture only. These are not token costs, an aggregate pass rate, or a claim about a real model. For deterministic checks without Ollama, run `(cd plugins/mcp && go test -run '^TestEval' -v .)`.

For repository development, AGENTS.md points coding agents to the framework-first skill. Read it before changes. Real gofmt on changed Go files, followed by a clean gofmt -l check, is mandatory before every Go commit; CI is the backup gate. Installing a skill in an external agent remains an explicit client action.
