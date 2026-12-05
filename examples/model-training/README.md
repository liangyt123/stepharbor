# Model training / 模型训练调度

[Examples / 示例索引](../README.md) · [Architecture / 总架构](../../ARCHITECTURE.md)

## Overview / 概述

Four asynchronous mock jobs persist callback waits. Weighted resource admission permits two 4 GiB simulations under an estimated 8 GiB limit.

四个模拟异步训练任务持久化回调等待；加权资源预算允许估算 8 GiB 容量内同时运行两个 4 GiB 任务。

## Architecture / 架构流程

```mermaid
flowchart TD
  A[Submit training 提交] --> B[Durable wait 持久等待]
  A --> C[Weighted admission 加权准入]
  C --> D[Mock trainer 模拟训练]
  D --> E[Artifact 产物]
  E --> F[Callback 回调]
  F --> B
  B --> G[Result 结果]
```

**Reusable packages / 复用模块:** workflow.Async, resource, artifact, queue.Events.

## Run / 运行

From the repository root with Go 1.24+; SQLite examples require CGO and a C compiler.

所有命令从仓库根目录运行；涉及 SQLite 的示例需要 CGO 与 C 编译器。

```sh
go test -v ./examples/model-training
```

## Expected behavior / 预期结果

Check stable submission keys, duplicate callbacks, permit release, artifact verification and best synthetic loss.

验证稳定提交 key、重复回调、许可释放、Artifact 校验与最佳模拟损失。

## Boundaries / 能力边界

Local in-memory provider and estimated resource units; no real GPU allocation or durable external execution ledger.

本地内存模拟执行器与估算资源单位；没有实际 GPU 分配或持久化外部执行账本。

## Additional notes / 补充说明

Four jobs submit idempotent requests to a deterministic simulator and
persist callback waits before any training finishes. A recreated plan
resumes from durable events, including duplicate callbacks. A local
weighted Resource budget admits two simulated 4 GiB jobs under an 8 GiB
limit, and releases permits after completion. Artifact references preserve
mock checkpoints; a single worker can resume every completion.

No GPU, real training, distributed GPU allocator, or durable external
execution ledger is implemented. The mock provider is in-memory, while
the workflow queue is durable. Production execution requires a real
idempotent provider and distributed resource/usage reconciliation.
Run `go test -v ./examples/model-training`.
