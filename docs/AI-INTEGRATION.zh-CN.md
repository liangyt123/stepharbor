# AI 接入（本地操作者预览）

[English](AI-INTEGRATION.md)

Skill 指导 AI 开发与操作；CLI 和 MCP 复用同一 JSON 协议、能力注册服务和持久执行引擎。Service 常驻运行，AI 会话断开不取消已经接收的任务。不允许任意代码或 Shell 执行。

## 编码 AI 如何发现框架能力

先读取可信框架源码版本上的 [AGENTS.md](../AGENTS.md) 与 [StepHarbor Skill](../.agents/skills/stepharbor/SKILL.md)。使用原生发现或显式读取；下游团队参见[多仓库联合开发最佳实践](DEVELOPMENT-WORKSPACE.zh-CN.md)。在框架根目录查询能力及按需安装贡献者 Git Hook：

```sh
python3 scripts/plugin_catalog.py --find 'HTTP JSON client'
python3 scripts/plugin_catalog.py --find '鉴权' --scope core
python3 scripts/plugin_catalog.py --find 'proof' --scope plugin
bash scripts/install-hooks.sh
```

无需 AI 上下文注入 Hook。统一搜索覆盖
[核心职责索引](../src/capabilities.json) 与 [插件目录](../plugins/catalog.json)，
返回匹配的包、源文件和文档入口。核心索引还记录不属于该包的职责与常用 API
线索。实际签名、行为、依赖和测试必须查阅源码确认，不能根据搜索命中
就认定两个能力等价。Git Hook 检查暂存索引，不保证 AI 理解或遵守规则。

这是开发期能力发现。运行期 MCP 客户端仍使用 list_workflows 和
describe_workflow 获取已注册的能力及实时 Schema，不会自动获得所有 Go API。

## 安装与启动

从可信仓库源码在 Unix-like 环境构建，需要 Go 1.25+、CGO C 编译器、OpenSSL 和 Python 3。核心与 MCP 模块使用相同 Go 版本要求。

```sh
bash scripts/install-ai.sh "$HOME/.local/share/stepharbor-ai"
"$HOME/.local/share/stepharbor-ai/stepharbor" serve
```

安装器在新目录编译两个二进制、复制 Skill、生成私有 token 文件及 MCP 配置模板，不覆盖已有安装或 AI 客户端配置，也不自动启动。审阅 mcp-config.example.json 或 codex-config.example.toml 后合并所需配置，并将完整 .agents/skills/stepharbor 目录复制到客户端支持的 Skill 目录。默认服务地址为 http://127.0.0.1:8787。配置仅允许字面回环 IP；勿将 token 放入共享配置、日志或对话。必须保持独立的 Service 运行。

## 能力接口

| 模式 | 注册接口 | 提交工具 |
|---|---|---|
| Task、Workflow、Search、Tree、FanOut | RegisterHandle | submit_run |
| DAG | RegisterGraph | submit_workflow / create_graph / append_nodes / seal_graph |

先 list_workflows、describe_workflow 获取类型、Schema 和操作清单。普通能力用 input，DAG 用 nodes；分别通过 validate_input 或 validate_graph 校验。get_status / get_result / cancel_run 共享生命周期接口。结果尚未就绪时返回 not_ready；重复 ID 返回 already_exists，响应不确定时先查询同一 ID。图终态不等于所有节点成功，Search 完成不等于研究收敛。取消不会撤销外部副作用。

内置演示能力 sum（DAG）和 double（Task）可直接调用。其他能力须由开发者显式注册，Schema 描述输入，严格 Go 解码和类型化校验负责执行约束。

```sh
cli="$HOME/.local/share/stepharbor-ai/stepharbor"
printf '%s' '{"operation":"list"}' | "$cli" call
printf '%s' '{"operation":"submit","capability":"double","run_id":"double-001","input":21}' | "$cli" call
printf '%s' '{"operation":"result","capability":"double","run_id":"double-001"}' | "$cli" call
```

成功结果为 data.value = 42；未就绪时查询状态后重试读取。DAG 示例见 examples/ai-integration/diamond.json。安装后客户端通过同一服务读取结果，不直接操作数据库。

## 验证与模型评测

默认 CI 验证 SDK 协议、Race、安装、真实 MCP 子进程、CLI 与 SQLite 服务。MCP 进程重启后仍可追加开放图并读取结果。

真实模型评测为可选模式。自行启动本地 Ollama（127.0.0.1:11434）并安装支持工具调用的本地模型，例如硬件允许时使用 qwen3:8b：

```sh
STEPHARBOR_EVAL_MODEL=qwen3:8b bash .github/scripts/ai-smoke.sh
```

脚本启动临时服务和数据库，加载实际 Skill 与操作参考、真实 MCP Schema，模型自主选择工具。评测校验发现、校验、建图、追加、封闭、状态和结果读取，以及实际节点依赖、终态、数值和最终 JSON 答案。最多 20 轮、32 次工具调用、5 分钟；只允许专用 sum 测试能力和固定评测 ID，不自动下载模型，不使用私人数据。默认 CI 不执行模型评测，目前尚无真实模型分数。

每个已启动的评测在详细测试日志输出一条 `EVAL_RESULT` JSON，提示词来自已安装 MCP 启动器旁的 Skill 和操作参考。`pass_clean` 表示四个不同节点各自成功、答案正确且没有被拒的工具请求；`pass_after_rejection` 表示被拒后纠正并完成。封图后等待结果的正常轮询不算拒绝。`mismatch`、`outside_fixture`、`budget_exhausted` 表示该次未通过；服务异常或未知错误为 `unscored`，未启用模型则不计为尝试。轮数、工具请求数、被拒次数、尚未就绪的正常轮询数和耗时只描述本次用例，不等于 token 成本、整体首发命中率或真实模型成绩。离线验证：`(cd plugins/mcp && go test -run '^TestEval' -v .)`。

## 边界

当前仅单操作者本地 HTTP / MCP stdio，非多租户服务；不能默认远程暴露。CLI 仅提供两个演示能力，其他业务需要注册。Skill 是开发和操作指引，不是执行安全隔离机制。服务端和注册回调必须继续负责权限、输入验证与资源预算。

仓库开发由 AGENTS.md 指引编码代理先加载框架优先 Skill。每次 Go 提交前必须实际执行 gofmt -w，并用 gofmt -l 确认最终内容无格式问题；CI 只是兜底。外部客户端安装 Skill 仍需显式操作。
