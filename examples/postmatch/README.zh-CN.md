# 帖子匹配

[English](README.md)

[示例索引](../README.zh-CN.md) · [总体架构](../../ARCHITECTURE.zh-CN.md)

## 概述

对帖子做规范化、审核、内容理解、人物召回与精排，再生成决策、执行互动并完成任务。

## 架构

**[在线预览架构文档](https://liangyt123.github.io/stepharbor/architecture-postmatch.html)** · [全部示例架构](https://liangyt123.github.io/stepharbor/architectures-zh.html)

本地重新生成（在仓库根目录执行）：`python3 scripts/generate-example-architecture.py --example postmatch`。生成后可在浏览器打开本地文件 `architecture/architecture.html`。在线预览对应官网最近一次成功发布的 main 版本；本地生成对应当前检出的源码。


**复用模块：** workflow, matching, retrieval, rank, similarity, cache, operation, queue.

## 运行

在仓库根目录使用 Go 1.25+；SQLite 需要 CGO 和 C 编译器。其他存储后端参见[场景验证](../SCENARIOS.zh-CN.md)。

```sh
POSTMATCH_DEMO=1 go run ./examples/postmatch
go test -v ./examples/postmatch
```

审核拒绝或超时会直接将任务标记为 `rejected`。`match` 按向量相似度召回前 50，按粗排相似度 60%、主题 25%、记忆相似度 15% 精排，最多保留三名且分数至少 0.5。演示模式创建 postmatch.db 并启动本地服务。外部模式设置 DB_DRIVER、DB_DSN、UNDERSTAND_URL、DECIDE_URL、REVIEW_URL；审核服务用 CALLBACK_URL 和 CALLBACK_TOKEN。旧数据库升级前停止旧 Worker。

### 详细命令

按顺序执行以下命令，服务与客户端使用不同终端。根据日志和响应替换示例 ID、key 或地址。

```sh
curl -fsS http://127.0.0.1:8080/v1/posts \
  -H 'Authorization: Bearer demo-user' \
  -H 'Idempotency-Key: demo-1' \
  -H 'Content-Type: application/json' \
  -d '{"text":"I am learning Go"}'
```

```sh
curl -fsS http://127.0.0.1:8080/v1/posts/POST_ID \
  -H 'Authorization: Bearer demo-user'
```

## 预期结果

通过预置人物和模拟模型服务生成持久化帖子处理结果。

## 能力边界

本地演示鉴权及模型服务；生产 SQL 目录与模型服务由外部提供。

## 运行时与退出契约

Engine 统一管理模型操作、Worker 与 HTTP 服务；HTTP 服务异常会传播到运行时并取消其他组件。启动过程中已创建的客户端也会在退出时释放。

记忆向量通过按版本隔离的 Ristretto SWR 缓存读取，软 TTL 1 分钟、硬 TTL 5 分钟，估算向量成本预算 32 MiB（不是 RSS 上限）。缺失向量缓存为空结果；更新记忆应使用新版本。Engine 管理刷新生命周期，前台加载复用当前 Worker 的数据库许可；后台刷新也复用 Engine 的数据库许可，并受自身有界 Worker 限制。通用缓存装配由 plugins/cache/vectors 的 VersionedVectors 完成，业务只传容量与数据加载函数。

从 [`workflow.go`](workflow.go) 的 `workflow.Flow` 可以顺序看到各步骤和对应的 Go 处理函数。普通步骤完成后进入下一步，`Await` 等待审核回调，拒绝或超时由审核处理函数直接结束。`matching.go` 集中定义召回和精排，`api.go` 负责在同一事务内创建帖子并入队，`main.go` 装配运行时组件。
