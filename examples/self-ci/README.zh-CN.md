# Self-CI：StepHarbor 自验证

[English](README.md)

需要 Go 1.24+、CGO 和 C 编译器，从模块根目录运行：

```sh
go run ./examples/self-ci --target go
```

这是实际工程负载，而非 automated-testing 中的模拟远程执行器。GitHub Actions 提供代码检出、Go 工具链、Runner 和产物上传；StepHarbor 使用 RunSearch 生成三个固定检查任务，两个子 Worker 执行真实 Go 命令，SQLite 持久化检查点及汇聚回执，父任务汇聚全部结果。命令非零退出、结果缺失、子任务失败或取消、超时均阻断本地门禁。

| 检查 | 实际命令 |
|---|---|
| 静态检查 | go vet ./... |
| 核心测试 | go test -short -count=1 -timeout=2m ./src/workflow ./src/search ./src/orchestration |
| 应用 API 测试 | go test -short -count=1 -timeout=2m . |

```mermaid
flowchart TD
  A[GitHub Actions Runner] --> B[StepHarbor RunSearch]
  B --> C[静态检查]
  B --> D[核心测试]
  B --> E[应用 API 测试]
  C --> F[持久汇聚回执]
  D --> F
  E --> F
  F --> G{全部通过?}
  G -->|是| H[门禁通过]
  G -->|否| I[非零退出]
```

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
