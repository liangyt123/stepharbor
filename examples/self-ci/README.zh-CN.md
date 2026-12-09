# Self-CI：StepHarbor 自验证

**[在线预览架构文档](https://liangyt123.github.io/stepharbor/architecture-self-ci.html)** · [全部示例架构](https://liangyt123.github.io/stepharbor/architectures-zh.html)

本地重新生成（在仓库根目录执行）：`python3 scripts/generate-example-architecture.py --example self-ci`。生成后可在浏览器打开本地文件 `architecture/architecture.html`。在线预览对应官网最近一次成功发布的 main 版本；本地生成对应当前检出的源码。

[English](README.md)

需要 Go 1.25+、CGO 和 C 编译器，从模块根目录运行：

```sh
go run ./examples/self-ci --target go
```

这是实际工程负载，而非 automated-testing 中的模拟远程执行器。GitHub Actions 提供代码检出、Go 工具链、Runner 和产物上传；StepHarbor 使用 RunSearch 生成三个固定检查任务，两个子 Worker 执行真实 Go 命令，SQLite 持久化检查点及汇聚回执，父任务汇聚全部结果。命令非零退出、结果缺失、子任务失败或取消、超时均阻断本地门禁。

| 检查 | 实际命令 |
|---|---|
| 静态检查 | go vet ./... |
| 核心测试 | go test -short -count=1 -timeout=2m ./src/workflow ./src/search ./src/orchestration |
| 应用 API 测试 | go test -short -count=1 -timeout=2m . |


成功时输出三个通过结果与 SELF_CI gate=APPROVED。工作流上传临时目录中的命令日志和 SQLite 数据库。命令在源码中固定，不经 shell 执行。断言失败直接作为失败结果，不自动重试；提交中断后可能重新执行命令，不保证子进程恰好一次执行，本例也未验证跨 Runner 恢复。原有全量 CI、Race、多后端、性能及 Pages 工作流均保留，Go 检查门禁不直接授权网站发布；Website 使用下述独立目标。

[真实工作流](../../.github/workflows/self-ci.yml)

子 Worker 的执行超时为 3 分 10 秒、租约为 4 分钟，每次检查最多一次自动尝试；子进程自身限时 3 分钟。

## 网站质量验证

需要 Python 3、Node.js 22 和 Playwright Chromium（Ubuntu / WSL 安装依赖）：

```sh
npm install --prefix /tmp/stepharbor-website-browser --no-audit --no-fund playwright@1.58.2
/tmp/stepharbor-website-browser/node_modules/.bin/playwright install --with-deps chromium
NODE_PATH=/tmp/stepharbor-website-browser/node_modules go run ./examples/self-ci --target website
```

同一个 RunSearch 计划生成四个固定检查任务：静态 HTML/链接/JS 校验、桌面 1280px、移动 390px、移动 320px。两个子 Worker 调度实际检查，浏览器检查各自复用本地预览 Handler 并绑定独立临时端口，验证插件目录、双语示例、交互状态和布局。无需外部模型、远程服务或公网预览。

[Website 工作流](../../.github/workflows/website.yml) 负责工具安装和产物上传；仅 main 分支且 Self-CI 全部通过才能发布 Pages。任一失败、缺失或超时均阻断发布。日志与 SQLite 数据库保留在输出的临时产物目录中。这里是固定矩阵而非动态 DAG，也不包含自动修改源码；不保证子进程恰好一次执行或跨 Runner 恢复。

## 可选的针对性代码审查

默认 Self-CI 与 GitHub 工作流只执行确定性检查，模型请求为零。
普通业务功能、文档、具备回归测试的修复不需要独立模型审查。
暂存一组完整变更后，可选运行离线路径风险规划：

```sh
go run ./examples/self-ci --target review-plan --base HEAD
```

JSON 报告包含 base/target Git 树标识、建议角色与 model_requests=0。
路径分类仅供参考，空建议不证明安全。并发、事务、恢复、安全等实质风险
仍须针对性检查、契约测试和适当人工审查。规划不会调用模型。

仅存在实际剩余风险、操作者授权模型及源码披露时，显式选择必要角色：

```sh
export STEPHARBOR_REVIEW_MODEL=your-installed-model
go run ./examples/self-ci --target review --base HEAD --roles reliability
```

允许 architecture,reliability,security,tests；缺失、未知或重复角色在模型初始化
前拒绝，不再隐式启用全部角色。只有授权的 OpenAI 兼容服务才可设置
STEPHARBOR_REVIEW_ENDPOINT 与 STEPHARBOR_REVIEW_API_KEY。模型接收有界 Diff、
索引及源码片段；审查执行完成不表示代码通过。整分支审查指定实际 base。
在基线、目标树、模型配置、角色及风险均未变化时复用现有报告，不反复调用。
当前不维护跨运行模型缓存，也不能阻止人为重复执行。仅在出现实际新风险或
证据改变时重新审查；零至三轮是上限而非配额。发现需用源码和测试核实。
不执行模型生成的命令，正常 PR 人工审查和确定性 CI 仍独立。
