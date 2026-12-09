# 数学发现

新版 v5 是唯一实现，复用 StepHarbor 原生 DAG、IterationPlan、Beam、History、Ollama 和 Lean。完整参数与验证边界见 [英文说明](README.md)。

```sh
python3 examples/math-discovery/scripts/deploy.py coverage math-001 --offline
python3 examples/math-discovery/scripts/deploy.py coverage math-001 --offline --resume
python3 examples/math-discovery/scripts/deploy.py explore explore-001 --topic "费马大定理"
python3 examples/math-discovery/scripts/deploy.py discover discover-001 --topic "整数恒等式"
python3 examples/math-discovery/scripts/deploy.py draft draft-001 --topic "整数恒等式"
python3 examples/math-discovery/scripts/deploy.py proof proof-001 --theorem-file examples/math-discovery/results/draft-001.theorem.txt
```

默认使用 Ollama 的 openbmb/minicpm5-2b。定理文件必须人工审核；离线测试不能认证证明。可选向量记忆（--vector-memory）需要已安装的嵌入模型及 Qdrant；--lean-copilot 需要单独准备的 LeanCopilot 工程。--rank、--jev、--polynomial-lean、--lean-session 按英文说明使用。部署入口校验报告后原子发布，使用新的运行 ID 和 research-v5.db；旧检查点不兼容。

真实 Ollama + Lean 验收：

```sh
python3 examples/math-discovery/scripts/verify_real.py --output examples/math-discovery/results/real-v5-001
```

按明确批准先替换，真实后端、可选后端、引理相关性排序和旧场景完整对等验收尚未完成，不宣称完全对等。

## 源码架构与工作流检查

**[在线预览架构文档](https://liangyt123.github.io/stepharbor/architecture-math-discovery.html)** · [全部示例架构](https://liangyt123.github.io/stepharbor/architectures-zh.html)

本地重新生成（在仓库根目录执行）：`python3 scripts/generate-example-architecture.py --example math-discovery`。生成后可在浏览器打开本地文件 `architecture/architecture.html`。在线预览对应官网最近一次成功发布的 main 版本；本地生成对应当前检出的源码。

### 如何理解 Math Discovery 的复杂度

这个示例包含多种不同编排方式，不应该全部压成一张巨大图：

- 探索阶段通过 `RoundNodes` 预先构造有界阶段图；模型返回类型化建议和证据数据，而不是任意 Go 代码或不受约束的 DAG。
- 研究与证明阶段使用有界候选生成、验证和持久化图执行；候选前沿、Beam/剪枝策略、证明回执是不同职责。
- 外部 `math-research` MCP 路径允许外部 Agent 创建图、根据证据追加节点并 Seal；拓扑的控制者与本地自主规划器不同。
- Lean、SageMath、Embedding/向量记忆、排序和模型 Provider 是可选能力集成，各自有资源限制和验证边界。

因此图看起来复杂，部分原因是真实领域范围同时覆盖探索、定理搜索、证明/反证、服务传输和可选后端，并不自动意味着架构设计错误。应该按模式分别查看。只有当审计定位到过长或高复杂度的入口分发函数、过多跨文件扇出、重复编排机制或无法解析的动态调用时，才提出优化候选。建议优先保持 CLI/服务装配与领域编排分离、模型提议与确定性校验/准入分离、证明证据验证与候选生成分离。不要仅为缩小图而拆包，也不要合并重试、持久化或证明语义不同的阶段。

## 统一研究与实时进度

```sh
python3 examples/math-discovery/scripts/deploy.py research study-001 --topic "整数幂恒等式" --rounds 8 --budget 24 --lean-session
```

探索 → 有界算术猜想与 Lean 验证 → 定理草稿，各阶段独立保存并校验报告。
草稿必须人工审核才能执行 proof。离线不草拟。使用新的 ID。
可使用 --model、--plan-model、--review-model、--draft-model 指定已安装的不同 Ollama 模型；未指定则共用主模型，默认 3 个 DAG Worker 并行执行。
stderr 实时显示阶段、节点、模型重试和 DAG 进度，stdout 仍为 JSON。
--quiet 关闭 Go 进度。在线 research/discover 支持 --vector-memory --jev --lean-copilot（实际用于 discover 阶段）。JevAny 每轮选择有界方向与预算；nomic-embed-text + Qdrant 在开始时检索有限检查、结束时保存可复算结果；LeanCopilot 对没有有限反例的类型化候选搜索证明，失败回退普通 Lean。未找到反例不等于证明，草稿仍需人工审核。

### 异构并行

默认 --workers 3 --gpu-parallel 1 --lean-parallel 2。独立探索角色、候选验证并行，
Ollama/Embedding/LeanCopilot 共用 GPU 限额，Lean 独立进程受 Lean 限额控制，
共享诊断 Session 与 JevAny 各自串行。限额是进程内请求准入，不是自动显存测量。
已运行的 Ollama 服务不会被重启，服务端并发设置可能更低。
开启 Copilot 的 discovery 请求结束后释放 Ollama 模型驻留。
恢复时使用原 Worker 数；旧串行任务使用 --workers 1。真实吞吐需本机验收。

### 证据驱动的费马型探索

费马型主题注入已知费马大定理与广义费马方程综述，
每轮使用不同指数签名，精确枚举 65536 个有序正整数对，
在同一有界区间检查 z，统计解、本原解及样例。报告校验器独立复算。
模型散文不作为后续阶段事实，只有检查过的实验结果或原始课题进入发现阶段；
至少存在一个已证明候选才生成草稿。暂不支持自动文献查新及通用实验语法，
发现阶段仍只支持二变量算术等式。

### 定理双向搜索

proof 模式在同一持久化迭代 DAG 内搜索原命题 P 和程序构造的严格否定 ¬P。
预算允许时两侧均保留验证机会，Lean 证明原命题为 proved，证明完整否定为
refuted，耗尽预算仍未判定为 unknown。相互矛盾的证明回执使任务失败。
新增固定归纳、分情况和反例尝试模板；--lean-copilot 与 --jev 支持 proof，
沿用 GPU 限额和公理检查。已准入的同轮节点仍正常完成，结论产生后停止下一轮。
尚未实现任意 tactic 生成及递归辅助引理搜索。检查点版本更新，请使用新 ID。

### 可选 SageMath 数学计算

在 Linux/WSL 安装 SageMath 并确保 sage 命令在 PATH 中：

```sh
python3 examples/math-discovery/scripts/deploy.py explore ec-001 --topic "研究小素数域椭圆曲线倍点与逆倍点的循环结构" --sage --rounds 3
```

research 模式也支持 --sage，仅传给 explore 阶段。每轮规划最多一个类型化数学
操作，由既有 DAG 节点执行；使用独立整数算法复算后才进入评审与后续研究。
支持小整数分解、循环群乘数作用和小素数域椭圆曲线倍点映射；具体边界见
[plugins/sage](../../plugins/sage/README.md)。不执行模型生成的 Python，
不隐式下载，不把有限实验视为一般定理。原费马枚举仍保留；一般定理证明
仍通过 proof 和人工审阅的命题完成。

数学工具目录可离线查看：

```sh
go run ./examples/math-discovery -math-tools
```

规划模型读取同一 catalog.json，新增同余方程、整数多项式求导、有限域求根和小矩阵行列式。新增操作须同时注册 Sage 实现和独立验证算法，无需更改应用调度器。

### 商业模型与外部 AI 接入

模型推理默认仍走 Ollama；指定 --provider openai-compatible 后使用兼容 Chat Completions JSON-object 的服务。配置完整 endpoint、实际模型 ID，API 密钥仅从 STEPHARBOR_LLM_API_KEY 环境变量读取。部署不再准备本地 Ollama；可选 Lean/Sage 仍按需准备。不同商业模型的 JSON 模式和 token 字段需兼容；--chat-token-field max_completion_tokens 可用于相应模型。云端推理暂不支持原 Ollama embedding 向量记忆。

```sh
python3 examples/math-discovery/scripts/deploy.py explore cloud-001 --topic "Study cyclic groups" --provider openai-compatible --endpoint 'https://YOUR_PROVIDER/v1/chat/completions' --model 'YOUR_MODEL_ID' --sage
```

外部 AI 主导模式无需任何本地或商业 LLM API。先设置本地 STEPHARBOR_TOKEN（32–512 字节），启动数学服务：

```sh
go run ./examples/math-discovery -serve-math -sage -db math-tools.db -lean-project examples/math-discovery/lean
```

只用 Sage 时增加 -math-compute-only。通用 Lean 命题需通过 -theorem-file 指定人工审阅文件；远程模型只允许提交受控算术表达式及固定证明配方。可选 -lean-copilot 使用已准备项目。

复用 plugins/mcp（Go 1.25）：在该目录运行 go build -o stepharbor-mcp .，客户端配置该 stdio 程序和同一 STEPHARBOR_TOKEN、STEPHARBOR_URL=http://127.0.0.1:8787。list_workflows / describe_workflow 发现 math-catalog、math-compute、math-prove、math-refute、math-research；submit_run、get_status、get_result、cancel_run 复用持久化任务协议。math-research 使用 create_graph/append_nodes/seal_graph/submit_workflow；get_partial_result 在开放 DAG 中读取已成功节点的持久化证据，外部 AI 根据结果追加下一步，不是服务器自主调用 LLM。依赖表示顺序，参数由调用方明确填写。

服务仅监听本地且使用单一操作者令牌，不直接暴露公网，不是多租户授权服务。普通豆包 App 是否可配置 MCP 由客户端决定。

### 外部 AI 证明迭代与记忆

math-proof-catalog 返回受控证明动作、固定模板及路径限制。math-prove/math-refute 回执返回未解决目标的显示结构 Goals、Mathlib find 返回的 Premises（若可获得）；这是显示解析，不是语义 AST。外部 AI 在 math-research 中可追加依赖上一条未解决回执的证明节点，每次延长一个动作，最多四步；apply:name / exact:name 必须来自该父节点的引理查询。完整路径由 Lean 重新验证，不能提交外部自报的回执。math-memory 按精确命题及 Lean 项目读取已验证的初始证明配方，自动保存成功回执，复用 SQLite knowledge 目录；复用时仍需重新验证。操作员用 -math-max-nodes（1–128，默认24）设定每个研究 DAG 上限，客户端可提前 seal，不可自行放宽限制。调整限制需要新研究 ID；旧绑定的数据不会删除。不是任意 Lean REPL 或向量检索。

### 递归引理组合（外部 AI）

math-proof-catalog 返回 ReviewedGoals（保守的外层合取拆分，g/gl/gr 等 ID）。math-prove/math-refute 可选择 Goal 或类型化 Equality，两者互斥。外部 AI 可在 math-research 中为子命题建立证明节点，再追加 Path=combine、依赖 1–4 个已证明正命题的节点；允许递归组合，最大深度4、完整 Lean 源码最大32 KiB。服务仅重放自己持久化的父回执，不接收源码或自报证据。组合时在独立 namespace 重放每个父证明，再证明当前目标并检查公理。已知合取用 And.intro；其他目标尝试受控 tactic，失败仍为 unknown。暂不重放 Copilot 源码，不自动抽取带局部上下文的任意子目标，也不将复合证明配方写入旧记忆目录。绑定升级后使用新 run ID；旧数据保留。可设置 STEPHARBOR_LEAN_PROJECT 指向已准备的 Mathlib 项目，运行 go test -run TestRecursiveLemmaReplay -v ./examples/math-discovery 进行真实验收。

### Lean 原生局部目标闭合与回填

MCP 未解决证明可以返回 SemanticGoal：固定 Lean tactic 在实际 metavariable 上读取局部上下文，使用 mkForallFVars 闭合表达式，再输出命题显示。旧 Go 算术诊断解析已移除。LocalLemma 只在该命题通过现有安全语法门槛后提供。LocalGoal=true 独立证明，Path=close-context 仍按原证明及已验证引理回填并检查公理。支持单目标、最多16个绑定、最多4096字节显示；复杂语法、未解 metavariable 和不支持的目标会被拒绝或仅返回显示。不是任意 Lean 源码入口，也不保证任意 Expr 可以无损重新解析。使用新研究 ID。

## 豆包工作桌面端：外部 AI 主导实验（不使用 ChatGPT 额度）

这是上面的外部 AI 模式，不是另一个研究引擎。豆包负责提出猜想、选择下一步和解释证据；本地 StepHarbor 执行持久化 DAG，Sage/Lean 计算与验证。数学 MCP 服务本身不调用 Ollama 或商业模型 API；自主 Ollama research 模式仍是另一种运行方式。豆包自身的使用限制另计。

### 一键启动（推荐，Linux / WSL）

```sh
python3 examples/math-discovery/scripts/deploy.py mcp --client doubao
```

已准备独立 Cloudflare named tunnel 与 DNS 后：

```sh
python3 examples/math-discovery/scripts/deploy.py mcp --client doubao \
  --hostname mcp.example.com --tunnel YOUR_TUNNEL_UUID
```

使用 --prepare 显式准备 Lean/Mathlib；默认只检查已安装工具，不下载模型。
需要 Sage 时加 --sage；只计算时加 --sage --math-compute-only。
--theorem-file 指定人工审核的命题。默认监听 127.0.0.1:8787 和 8790，
可分别用 --service-port 与 --port 修改，绝不绑定公网。
--id 默认 math-mcp，复用独立私有数据库和两份 token；
--state-dir 默认 ~/.local/share/stepharbor/math-mcp。
脚本构建并管理现有两个 Go 服务以及可选 Tunnel，自动检查未授权拒绝、
MCP 初始化、工具发现、实际 list_workflows 调用和数学能力；
指定域名时还检查公网 HTTPS。成功后输出连接器 URL 和私有 remote.token 文件路径，
不会在日志输出密钥。仅在本机读取该文件，将内容填入豆包 Authorization Header。
数学服务的证明、形式化、计算和研究节点 Worker 单次执行预算为 4 分钟，
Lean/Sage 与隔离复查仍保留自身较短的限时。鉴权、协议、能力、输入校验及
启用原生 Lean 时的隔离与复查验收通过后，先输出连接配置，proof_execution
为 pending。普通证明健康自检与服务运行解耦，每项观察最多 5 分钟；
任务失败、取消、观察超时或一致的未证成回执只报告 degraded，服务继续接收请求。
首个未通过的检查结束本次健康观察；这是启动时的快照，不是持续监控，也不代表
后端已通过验收或自动禁用了能力。仅输出有限的故障分类，不输出任意诊断或密钥。
协议、安全检查失败、证明证据不一致、Ctrl-C 或任一子进程退出仍停止本次服务，
保留数据库，不删除历史运行。
不自动安装 Sage、cloudflared，不创建 Cloudflare 账号、Tunnel 或 DNS。
不会启动 Ollama 或调用商业模型。真实豆包客户端兼容性仍需验证。

### 1. 手动本地启动（Linux / WSL）

先按本例准备 Lean/Mathlib；只有需要 Sage 计算时才安装 Sage 并添加 `-sage`。建议用三个终端，分别运行数学服务、MCP bridge、Tunnel。在受保护的环境配置中生成两份不同的高熵 token（例如分别使用 openssl rand -hex 32）；不要把真实 token 写入 Git、URL、命令行参数或聊天记录。

终端 A：设置私有 STEPHARBOR_TOKEN，再从仓库根目录运行：

```sh
go run ./examples/math-discovery -serve-math -db math-tools.db -lean-project examples/math-discovery/lean -math-max-nodes 24
```

需要 Sage 计算则添加 `-sage`；只有 Sage 而没有 Lean 时使用 `-sage -math-compute-only`，此时不能执行 Lean 证明。任意一般命题仍需操作者先审阅并通过 `-theorem-file` 提供；不要允许远程模型写入或替换该文件。

终端 B：设置相同的内部 STEPHARBOR_TOKEN 和另一份私有 STEPHARBOR_MCP_TOKEN，再运行：

```sh
export STEPHARBOR_URL=http://127.0.0.1:8787
export STEPHARBOR_MCP_TRANSPORT=http
export STEPHARBOR_MCP_LISTEN=127.0.0.1:8790
(cd plugins/mcp && go build -o ../../stepharbor-mcp .)
./stepharbor-mcp
```

如果豆包客户端能够访问本机的 loopback（包括 WSL 端口转发），可先测试 `http://127.0.0.1:8790/mcp`；如果客户端通过云端访问或拒绝本地地址，再使用下面的 HTTPS 隧道。不要改成 0.0.0.0。

### 2. 可选 Cloudflare Tunnel

依照 [MCP 插件部署说明](../../plugins/mcp/README.md#cloudflare-tunnel-optional-deployment) 创建独立的 named tunnel、DNS 和私有凭据。终端 C 仅需远程 STEPHARBOR_MCP_TOKEN，运行：

```sh
python3 scripts/deploy-cloudflare.py --tunnel YOUR_TUNNEL_UUID --hostname mcp.example.com
```

替换 UUID 与域名。脚本检查本地鉴权、initialize 和 tools/list 后启动隧道；不代表公网或真实豆包已通过验收。无需公网 IP 或开放入站端口。Cloudflare 会终止 HTTPS，勿缓存 /mcp；只暴露 MCP 路径，不暴露数据库、Ollama 或内部服务。

### 3. 配置豆包

使用支持自定义连接器的豆包工作桌面端，而不是默认假设普通网页/手机聊天支持。第三方接入文档示例见 [flomo](https://help.flomoapp.com/advance/mcp/connect-doubao.html)；界面名称随版本变化。

在插件/连接器页面新建自定义连接器：

| 字段 | 配置 |
| --- | --- |
| 名称 | StepHarbor |
| 传输 | HTTP（Streamable HTTP） |
| URL | https://mcp.example.com/mcp（或经过验证的本地地址） |
| Header 名称 | Authorization |
| Header 值 | Bearer 加一个空格，再加私有 STEPHARBOR_MCP_TOKEN |

不要使用内部 STEPHARBOR_TOKEN。若客户端强制 OAuth，按 [已有 OAuth 网关说明](../../deploy/cloudflare/oauth/README.md) 部署并使用网关的公网 /mcp 地址，按 GitHub 登录授权，不要将 origin token 配入 OAuth 客户端。拒绝鉴权失败，不关闭服务认证。当前为单操作者信任域，授权客户端具有共享运行空间的操作权限。

### 4. 从只读发现到数学实验

先在新对话中发送：

> 使用 StepHarbor 连接器调用 list_workflows，并通过 describe_workflow 查看 math-catalog、math-proof-catalog、math-prove 和 math-research 中实际可用的能力。只报告真实工具返回及限制，不启动研究任务，不猜测未注册工具。

确认返回的是本地数学服务而非 sum/double 演示服务，再发送：

> 使用 StepHarbor 对二变量整数恒等式进行一个小规模验证实验。先读取实际能力及输入 schema，读取 math-proof-catalog 的模板，然后为一个简单受支持的恒等式使用新的 run_id 验证输入并提交初始证明。检查 get_status 和 get_result 的结构化证据。若初始配方失败且服务返回可继续的目标，再使用 math-research 开放 DAG 逐步追加证据驱动节点；遵守服务预算，结束时 seal 并读取最终结果。只有服务认证的证明才称为 proved；不能证明或反证则报告 unknown。不要生成任意 Lean 源码，不要伪造证据，不要取消其他任务。

Sage-only 服务应改用 math-catalog 和 math-compute 做有限计算，不能声称证明。遇到网络中断先以原 run_id 查询状态，不重新提交另一 ID；任务已持久化后，客户端断开不会自动取消。每次实验采用新的 ID，保留已存在的数据库和报告。

验收顺序：连接器发现 → 实际 math 能力发现 → 一次有界真实计算/证明 → 按需开放 DAG 追加与封闭 → 检查本地持久化证据。若连接失败，先区分 401（令牌/授权）、404（域名/路径）、502（隧道或 bridge）及协议协商问题。当前未完成真实豆包、用户 Cloudflare 域名及本地 Lean/Sage 联合验收，不承诺客户端一定可用。


## Agent 动态原生命题（实验性本地 MCP）

Go 通用 Proposition DSL 已移除。使用 Mathlib 原生命题字符串，无需手工定义数学类型。原有 Equality 和受审查 Goal 的证明接口继续保留。先构建隔离镜像：

```bash
docker build -f examples/math-discovery/scripts/native-lean.Dockerfile -t stepharbor-native:local examples/math-discovery/lean
IMAGE=$(docker image inspect --format '{{.Id}}' stepharbor-native:local)
python3 examples/math-discovery/scripts/deploy.py mcp --client doubao --prepare --native-lean-image "$IMAGE"
```

```json
{"Path":"simp","Proposition":"∀ n : ℕ, n + 0 = n"}
```

在本地 MCP 中先发现 live schema 和 NativeEnabled，再调用 math-formalize（只传 Proposition）、math-prove、math-refute，或通过 math-research 的 Proof 节点提交同一结构。支持 simp、omega、aesop、decide、exact 配方。DAG 原生节点当前只支持顺序依赖，不可用于已认证引理合并或 math-memory。启动时执行隔离后端自检；实际 MCP 启动还检查形式化及证明复查。Native.ReplayStatus=matched 仍是实验结果，ProofStatus=unverified。当前禁止通过本部署脚本把原生实验接口暴露到 Cloudflare 隧道。使用新研究 ID，保留已有数据库。旧的局部目标回填及证明记忆只适用于 Equality 或 reviewed Goal。真实 MCP/DAG 验收和生产证书仍需验证。

原生 Lean 现复用 `plugins/executor` 的统一 Docker 隔离执行器；旧 Python Docker 执行器已移除。部署脚本仍负责安装与进程监督，不负责数学容器执行。候选证明和独立复查分别使用固定资源配置的独立容器。


## 本地自主研究 Agent（复用 Harness）

先按上节启动现有本地数学 MCP 服务（需要原生 Lean 时配置隔离镜像，Sage 可选）。在另一终端运行已安装的 Ollama 模型；无需另建数学工具服务或执行器。
```bash
STEPHARBOR_TOKEN="$(cat "$HOME/.local/share/stepharbor/math-mcp/math-mcp/internal.token")" \
  go run ./examples/math-discovery -agent-topic "Study doubling on a finite cyclic subgroup" \
  -id cyclic-agent-01 -agent-turns 6 -db math-agent-v1.db
```

令牌使用服务内部令牌，切勿发送给模型或远程 MCP 客户端。可通过 -agent-service 指定已有字面 loopback HTTP 地址；默认 127.0.0.1:8787。模型端点和模型仍由原有 -provider、-endpoint、-model 配置。

Harness 每轮产生最多三个独立数学任务，统一提交现有 math-research 封闭 DAG。数学服务仍负责输入校验、并行执行和证据存储；Agent 进程只负责决策、读取图结果。稳定调用键对应稳定图 ID，节点 ID 绑定完整输入，冲突拒绝。最多 1–8 个逻辑轮次（含 answer），每次工具等待最多五分钟，超时不意味着服务端任务已取消。大型证据只返回明确的省略提示及持久化图 ID。上下文超过字节限制时停止继续生成，完整服务证据仍可读取。

恢复时使用相同数据库、ID、topic、模型、端点、轮数和未变更的数学服务部署及持久化库，追加 -resume。不要在恢复同一 run 时切换服务版本或删除服务证据。模型输出是 JSON action 提议而非供应商原生 tool-call；模型综述始终 unverified。当前 Agent 不负责跨图认证引理合成，也不替代原有并行 Search 策略。实际 Ollama 模型效果及生产原生证明认证仍需验收。

自主 Agent 现通过 `harness.RunService` 复用通用模型决策、服务发现、任务提交、证据读取和恢复；数学应用只提供领域提示词、模型调用和预算。该适配器采用新工作流版本，之前实验性 Agent 检查点保留但不能跨版本恢复，请使用新的 run ID，不要删除原数据库。

Harness 自主 Agent 现在从已注册数学 DAG 的描述中绑定工作流身份（`binding_id`），并在每次图操作中校验，避免用新的 Lean/Sage 后端版本恢复旧运行。身份来自服务现有的版本配置，不需要应用层重复维护。仍须保留原数学服务持久化库；相同绑定版本但更换数据库的情况不会自动识别。本次实验接口版本变化请使用新运行 ID，不删除旧数据。

数学服务的结构 Schema 由现有 `llm.Schema[T]()` 生成，并按当前 Lean/Sage 后端配置限制可用操作；域语义仍由实际 admission 校验。原生固定策略未能证明有效命题时，返回 `Native.Status=unknown`、`ProofStatus=unverified`，不产生证明或重放回执。真实 Lean CI 改为手动触发，普通 CI 保留快速回归；合并前须由操作者记录当前提交的本地真实验收。使用新 run ID 保留旧数据库。

### WSL 热态 Lean 诊断缓存（可选）

已经准备好的 Mathlib 工程可以放在 WSL 原生 Linux 文件系统，例如
`~/stepharbor-lean`，避免在 Windows 9p 挂载盘上反复读取小文件。

```sh
python3 examples/math-discovery/scripts/deploy.py mcp --client doubao --sage \\
  --lean-project "$HOME/stepharbor-lean" --lean-session --lean-parallel 1
```

CLI 与 MCP 共用单个 Session 的预热路径，由 `plugins/cache.Reader` 的 Release 策略管理独占使用、删除与释放，
复用现有 Lean 资源通道；普通成功证明仍由独立 Lean
进程验证、公理审计不变。热态诊断不等于正式证明，也不能保证最终证明达到秒级。
缓存仅包含会话，不包含正式证明回执。初始化或预热失败会打印原因并保留独立验证。
服务启动日志打印 `kill -HUP PID`，仅操作者可用该信号删除旧 Session 并重建，
不删除 Mathlib 文件、数据库或历史研究记录。配置指纹变化要求重启服务；运行期间不要修改依赖。
真实后端性能测试：

```sh
STEPHARBOR_LEAN_PROJECT="$HOME/stepharbor-lean" go test -v -timeout=12m ./examples/math-discovery -run '^TestRealLeanWarmSession$'
```
