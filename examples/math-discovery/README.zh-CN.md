# 数学研究示例

[English](README.md)

支持两种模式：自定义题目研究、固定多项式验证基准。使用 StepHarbor 原生 DAG、本地 Ollama 和持久化 SQLite。

## 自定义研究命题

```sh
sh examples/math-discovery/scripts/run.sh online fermat-001 --topic "研究费马大定理及其可能的初等证明路线" --rounds 2
```

Windows PowerShell：

```powershell
powershell -File examples/math-discovery/scripts/run.ps1 -Mode online -Id fermat-001 -Topic "研究费马大定理" -Rounds 2
```

默认仅下载 MiniCPM5-2B。每轮包括计划、背景、研究路线、有界实验、批判性汇总五个 DAG 节点；下一轮依赖上一轮汇总。默认一轮，最多八轮。报告位于 results/<ID>.json。相同题目、模型、轮数、运行模式和 ID 加 --resume 恢复。

当前自由题目模式输出研究思路而非任意定理的形式化证明。模型文字均未验证，只有指定的有限整数幂等式实验由精确整数算术独立核验。有限样例不能证明费马大定理；不执行模型生成的代码，不自动搜索外部论文，不下载额外模型，也不复用固定基准的向量库。任意命题的 Lean 形式化需要另行设计。

## 固定基准

```sh
sh examples/math-discovery/scripts/run.sh offline benchmark-001
sh examples/math-discovery/scripts/run.sh online benchmark-002
```

固定基准保留六类多项式目标、可选向量记忆和 Lean/LeanCopilot 验证。完整配置见 [英文说明](README.md)。
