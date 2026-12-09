# 模型训练服务

**自动生成架构文档：** 在仓库根目录执行 `python3 scripts/generate-example-architecture.py --example model-training`，打开本示例的 `architecture/architecture.html`。官网示例架构入口发布相同生成结果；不再维护手工图。

[English](README.md)

启动本地常驻服务，初始化四种模型配置与估算 8 GiB 资源额度，不主动提交训练。TRAINING_DIR 指定数据库与产物目录。

```sh
go run ./examples/model-training
curl -fsS http://127.0.0.1:8096/models
curl -fsS http://127.0.0.1:8096/resources
curl -fsS http://127.0.0.1:8096/runs -H 'Content-Type: application/json' -d '{"id":"run-c","modelId":"c"}'
curl -fsS http://127.0.0.1:8096/runs/run-c
go test -v ./examples/model-training
```

运行 ID 与模型 ID 分离；Submit + gormqueue.Write 原子写入运行记录和任务。相同重试复用任务，冲突返回 409；未完成查询返回 202，终态返回 200。固定 Executor Worker 领取有界 SQL 任务，执行前获取加权资源许可。回调通过持久运行记录核对物理任务身份，工作流查询执行器并校验产物，不信任回调结论。

内存模拟器仅供测试（`simulator_test.go`、`finish_test.go`）。HTTP 测试提交四个任务并验证结果，原场景测试保留确定性资源重叠、重复回调及重放验证。服务使用持久化 SQL 执行账本及终态通知意图。重启不重复已完成的模拟执行；未完成的纯模拟计算允许重算，回调重试直至确认。无真实 GPU 或外部计算 exactly-once 保证；SQL 领取具有 Fence，资源准入为进程级。工作流超时不代表外部执行已停止。

执行领取现在具有独立 SQL Fence 与租约。持久化模拟执行器显式选择可重算任务的过期回收，3 秒可续期租约。普通领取不会自动重跑已过期 Running 任务。资源额度仍为进程本地，不是分布式 GPU 调度。
