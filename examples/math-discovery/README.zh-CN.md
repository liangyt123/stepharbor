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
