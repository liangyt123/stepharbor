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

## 形式化证明研究（第一版）

```sh
printf '%s\n' '∀ x : ℤ, x + 0 = x' > theorem.txt
sh examples/math-discovery/scripts/run.sh research proof-001 --theorem-file theorem.txt --rounds 5 --max-attempts 15
```

输入是用户确认的单行 Lean 命题，不是可执行 Lean 程序。系统自动准备 Mathlib，模型只选择预定义证明动作；DAG 追加实际候选、独立运行 Lean、汇聚结果并根据失败诊断继续搜索。证明成功或预算耗尽时停止。报告记录原命题、候选证明源码、哈希、验证结果和 DAG 依赖。离线测试不会声明证明成功。

当前属于有限的整目标证明动作搜索，不支持任意引理生成、自动形式化或证明组合。仅允许 propext、Classical.choice、Quot.sound 三种标准公理；缺少公理报告或出现其他公理（包括 sorryAx）均判定验证失败。复杂定理（包括费马大定理）不应期待通过有限动作自动解决。请勿将不可信来源的命题文件当作可信输入。

### 引理分解与证明组合

对明确的外层合取命题 A ∧ B（带量词的子目标用括号包裹），系统自动分解为两个子目标、独立分配策略预算并记录 Lean 回执。只有两侧均验证成功，才追加依赖两个真实证明节点的组合节点，重放两侧证明并重新检查原命题。失败、篡改或缺失的回执不可组合。

```sh
printf '%s\n' '(∀ x : ℤ, x + 0 = x) ∧ (2 + 2 = 4)' > pair.txt
sh examples/math-discovery/scripts/run.sh research pair-001 --theorem-file pair.txt
```

当前仅支持受限的结构分解，不代表任意引理生成或费马大定理级别的证明能力。v2 证明图请使用新 ID。

### 递归合取搜索（v3）

支持最多三层、八个叶子目标。每个目标有稳定路径 ID、独立搜索历史和公平预算；最终组合节点依赖全部成功叶子，重新构造嵌套 And.intro 并由 Lean 验证原命题。失败回执提取最多四条 Lean 未解决目标显示文本，供下一轮策略选择参考，不把缺少上下文的目标直接执行。仍非任意命题的通用证明状态接口。v3 请使用新 ID。

准备好 Mathlib 后，可单独运行真实 Lean 集成测试（无需启动 Ollama）：

```sh
MATH_DISCOVERY_LEAN_TEST_PROJECT=examples/math-discovery/lean go test ./examples/math-discovery -run '^TestRecursiveCompositionRealLean$' -count=1 -v
```

常规 CI 使用模拟验证器；此集成测试未配置项目路径时跳过。

### 证明路径延伸（v4）

模型可以选择 intro、constructor 等受控起始动作。当失败回执包含 Lean 剩余目标时，下一轮可选择 intro/simp 等路径。延伸节点真实依赖同一子目标的失败节点，重放从原命题开始的完整路径，最多四个策略段。仍使用全局候选与轮数预算。最终组合重放成功叶子的完整路径。不运行模型生成的 Lean 源码，也不保存可执行的实时 Lean 状态。离线基准保持原有策略顺序，另有模拟测试覆盖路径延伸。v4 使用新 ID。

### 本地 Mathlib 定理检索（v5）

真实 Lean 尝试失败并留下目标时，重放可信前缀并调用本地 find tactic，检索限时 20 秒，最多保存八个解析出的定理名称。模型只能选择同一目标真实前驱回执中出现的名称，例如 intro/apply:Nat.add_zero。名称经过严格语法检查并以根命名空间的引用生成；最终完整证明重放与公理检查不变。检索失败回退原动作，不下载额外模型或向量索引。当前是有界本地前提检索，不是完整语义检索或新引理生成。v5 使用新 ID。

准备 Mathlib 后，运行实际定理检索与命名定理重放测试（无需 Ollama）：

```sh
MATH_DISCOVERY_LEAN_TEST_PROJECT=examples/math-discovery/lean go test ./examples/math-discovery -run '^TestMathlibPremisesRealLean$' -count=1 -v
```

### 自主辅助引理生成（v6）

在线形式化研究中，未分解的目标失败并留下未解决目标时，模型可提出一条独立辅助等式。只接受 Nat/Int、x/y、有限整数、加减乘和 pow 的结构化表达式，Go 解析并生成 Lean，证明及使用动作仍为白名单。DAG 独立验证引理，再追加依赖引理的原命题验证；引理失败则跳过使用，成功后重放完整证明。两次检查都预留全局候选预算。无需下载额外模型，不运行模型生成的任意代码。当前仅是受限的算术辅助引理合成，不代表任意数学命题的自主发现。v6 请使用新 ID。

### 跨任务证明记忆（v7）
在线形式化研究在现有 SQLite 中记录普通 Mathlib 成功与失败回执。按 Lean/Mathlib 环境标识与完全相同的叶子命题检索；成功策略在当前允许的候选中优先，失败策略降权但不禁止。新任务将提示快照写入根 DAG，恢复时不重新读取动态索引。所有路径仍需重新由 Lean 验证。排除离线、模拟与辅助引理回执；写入幂等。当前为精确匹配的策略记忆，尚非通用语义知识库。v7 使用新 ID。

### 自然语言自动形式化（待人工确认）

```sh
sh examples/math-discovery/scripts/run.sh research fermat-draft --topic "寻找费马大定理的初等证明"
# 检查 results/fermat-draft.json 和 results/fermat-draft.theorem.txt
# 确认或编辑命题后，使用新 ID 启动正式证明搜索
sh examples/math-discovery/scripts/run.sh research fermat-proof --theorem-file examples/math-discovery/results/fermat-draft.theorem.txt
```

第一步只使用已有 Ollama 模型，生成候选命题、解释、假设、限制及哈希，不安装 Lean、不执行候选，也不会声明证明成功。不覆盖已经编辑过的候选文件。第二步须由用户明确选择可信且语义正确的命题；例如“初等证明”这一方法限制并非 Lean 定理本身所能保证。无法表达的问题返回解释，不自动转为更简单的命题。

### 跨命题辅助引理知识库（v8）
真实 Mathlib 已验证的辅助引理按环境、结构化提案哈希、命题与来源写入 SQLite。新未分解命题按数域及运算符重合检索（最多扫描 128 条，返回四条）；普通证明失败后优先尝试排名最高的历史引理。独立复验与新命题应用均消耗现有预算；复验失败禁止使用。根 DAG 固化检索快照，报告记录知识库来源 ID。仅重建受控证明，不执行存储代码。当前是轻量词法检索，不保证数学相关性。v8 使用新 ID。

### 有界自主猜想研究

```sh
sh examples/math-discovery/scripts/run.sh discover explore-001 --topic "探索整数多项式恒等式" --rounds 5
sh examples/math-discovery/scripts/run.sh discover-offline explore-demo --topic "整数恒等式" --rounds 2
```

每轮提出一个受控 Nat/Int 等式，独立 Lean 验证后将实际结果传给下一轮。原生 DAG 每轮两个节点，候选内容自适应，最多八轮；非法或结构重复猜想跳过，未证明不等于证伪。真实验证成功的猜想写入现有 SQLite 引理知识库。新颖性始终标记未评估，不能声明原创发现，也不能以辅助等式证明用户输入的自然语言主题。相同配置加 --resume 恢复。

### 有界剪枝与精确反例
证明搜索根据 Lean 未解决目标及打印局部上下文的哈希、重复/停滞、路径深度和定理匹配评分；每轮只展开排名前三的前驱，其他暂缓而非判定不可解。相同渲染 tactic 序列去重，初始策略仍可选择。报告 Pruning 统计实际规划次数中的观察值，并非全局唯一状态数。自主猜想和辅助等式先用有界精确整数计算筛查，Nat 减法在零截断；有确切反例时拒绝并记录见证，不执行 Lean。未找到反例不代表证明成功。显示哈希不是 Lean 内核状态等价；束搜索不保证完备。theorem v9 / discover v2 使用新 ID。

### 自适应前沿与预算分配（theorem v10）
延伸束宽从固定三条改为 2–6 条（候选不足时更少），根据竞争分支、显示停滞和祖先状态重复扩大；排除动作耗尽的前驱，对已多次探索的前驱降权，候选过多时保留一个较少访问的探索名额。各前驱后继交错生成，避免单一分支占满 36 条延伸候选。全局验证预算、每轮验证上限和深度限制不变。新增耗尽前驱、祖先重复、入选前驱、峰值束宽、候选与实际选择数及规划次数；独立报告校验检查计数一致性。显示重复仍仅为启发式，不是精确状态等价。theorem v10 请使用新 ID。

### 实验性持久 Lean 诊断会话
形式化证明模式设置 `MATH_DISCOVERY_LEAN_SESSION=1`，通过 Lean 原生语言服务器复用同一版本化文档的失败诊断和定理检索。严格匹配文档及版本，只有明确的未解决目标可作为失败回执；超时、协议异常、其他错误/警告或候选成功时回退原独立进程。任何成功证明仍必须通过独立 Lean 内核及公理验证。会话仅在单次运行内存活，退出清理，不跨进程恢复；启用/关闭使用新 ID，恢复保持相同设置。当前默认关闭，真实 Mathlib 实测后再考虑默认启用。不下载新模型或引入额外服务。可用 `MATH_DISCOVERY_LEAN_TEST_PROJECT=examples/math-discovery/lean go test ./examples/math-discovery -run '^TestLeanSessionRealLean$' -count=1 -v` 验证。仍非可序列化的内部证明状态 API。

证明及辅助引理记忆迁移至通用 `plugins/knowledge`。旧数学专用表一次性事务复制且不删除，之后只写新目录；降级旧代码看不到新写入的目录记录，迁移时不要混用新旧版本。DAG 快照和独立复验不变。

普通自适应 DAG 通过 `plugins/search.IterationPlan` 复用既有 `src/search.Strategy`；节点 ID、绑定版本、检查点字段保持不变。新自适应任务统一走 DAG，旧 BindSearch 仅允许 `-legacy-search -resume` 恢复旧 ID。非自适应固定基准与特殊定理 DAG 保留各自语义。
