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
可使用 --model、--plan-model、--review-model、--draft-model 指定已安装的不同 Ollama 模型；未指定则共用主模型，串行执行。
stderr 实时显示阶段、节点、模型重试和 DAG 进度，stdout 仍为 JSON。
--quiet 关闭 Go 进度。在线 research/discover 支持 --vector-memory --jev --lean-copilot（实际用于 discover 阶段）。JevAny 每轮选择有界方向与预算；nomic-embed-text + Qdrant 在开始时检索有限检查、结束时保存可复算结果；LeanCopilot 对没有有限反例的类型化候选搜索证明，失败回退普通 Lean。未找到反例不等于证明，草稿仍需人工审核。
