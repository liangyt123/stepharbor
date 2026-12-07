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
