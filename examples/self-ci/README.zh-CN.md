# Self-CI：StepHarbor 自验证

[English](README.md)

需要 Go 1.24+、CGO 和 C 编译器，从模块根目录运行：

```sh
go run ./examples/self-ci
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

成功时输出三个通过结果与 SELF_CI gate=APPROVED。工作流上传临时目录中的命令日志和 SQLite 数据库。命令在源码中固定，不经 shell 执行。断言失败直接作为失败结果，不自动重试；提交中断后可能重新执行命令，不保证子进程恰好一次执行，本例也未验证跨 Runner 恢复。原有全量 CI、Race、多后端、性能及 Pages 工作流均保留，新增门禁不直接授权网站发布。

[真实工作流](../../.github/workflows/self-ci.yml)

子 Worker 的执行超时为 3 分 10 秒、租约为 4 分钟，每次检查最多一次自动尝试；子进程自身限时 3 分钟。
