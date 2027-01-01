# 持久化审批

[English](README.md)

[示例索引](../README.zh-CN.md) · [总体架构](../../ARCHITECTURE.zh-CN.md)

## 概述

Worker 提交异步审批，持久化回调 key 与截止时间，重启后继续等待事件或超时。

## 架构

**[在线预览架构文档](https://liangyt123.github.io/stepharbor/architecture-durable-review.html)** · [全部示例架构](https://liangyt123.github.io/stepharbor/architectures-zh.html)

本地重新生成（在仓库根目录执行）：`python3 scripts/generate-example-architecture.py --example durable-review`。生成后可在浏览器打开本地文件 `architecture/architecture.html`。在线预览对应官网最近一次成功发布的 main 版本；本地生成对应当前检出的源码。


**复用模块：** workflow.Async, queue.Events, httpkit, worker.

## 运行

在仓库根目录使用 Go 1.25+；SQLite 需要 CGO 和 C 编译器。其他存储后端参见[场景验证](../SCENARIOS.zh-CN.md)。

```sh
go run ./examples/durable-review serve
```

先启动 serve，再提交新 ID。复制日志中实际回调 key；初始轮次通常是 review-1:review:0:0。两分钟内发送回调；同目录 review.db 重启可恢复。返回 approved、rejected 或 timed out。Redis 模式使用同一实例和前缀，AOF 与 noeviction，默认不清理历史。

### 详细命令

按顺序执行以下命令，服务与客户端使用不同终端。根据日志和响应替换示例 ID、key 或地址。

```sh
go run ./examples/durable-review enqueue review-1
```

```sh
curl -fsS http://127.0.0.1:8090/callback \
  -H 'Content-Type: application/json' \
  -H 'X-Callback-Token: local-demo' \
  -d '{"job_id":"review-1","key":"review-1:review:0:0","payload":{"approved":true}}'

go run ./examples/durable-review result review-1
```

```sh
docker run --rm --name stepharbor-review-redis -p 127.0.0.1:6379:6379 \
  -v stepharbor-review-data:/data redis:7-alpine \
  redis-server --appendonly yes --maxmemory-policy noeviction
```

```sh
export REVIEW_STORE=redis
export REDIS_URL=redis://127.0.0.1:6379/0
export REVIEW_REDIS_PREFIX=durable-review
```

## 预期结果

按下方多终端命令验证批准、拒绝和超时。

## 能力边界

仅使用本地演示 token；生产环境需真实鉴权。

## 运行时与退出契约

Lifecycle Group 统一监督持久化 Worker 和回调 HTTP 服务；enqueue 与 result 仍可在独立进程执行，任务 ID 不变。

首次使用空数据库时，应先完成单进程建表，再运行其他 CLI 或 Worker；不要让多个进程并发执行自动迁移。生产部署应由独立迁移步骤完成 DDL。

serve 通过 Engine 统一注册工作流与 HTTP 服务，共享资源及生命周期；底层提交与回调接口有意保留原始任务 ID 和跨进程存储兼容性。

## 验证进程崩溃后不会重算已提交的步骤

与上面的正常停止不同，这个可执行示例在第二个步骤提交前直接结束工作进程。请在仓库根目录运行：

```sh
go test ./examples/durable-review -run '^TestCommittedStageSurvivesProcessExit$' -count=1 -v
```

接手的进程绑定同一工作流，通过同一 SQLite 文件和原任务 ID 等待结果，不再调用 Submit。独立的观察文件必须记录 `prepare(7)` 一次、`apply(21)` 两次，最终结果为 `22`。这验证的是已经提交的 Transform 检查点；不保证外部操作恰好执行一次，中断的步骤仍须能安全重试。
