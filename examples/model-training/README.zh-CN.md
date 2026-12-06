# 模型训练服务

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

运行 ID 与模型 ID 分离；SubmitSQL 原子写入运行记录和任务。相同重试复用任务，冲突返回 409；未完成查询返回 202，终态返回 200。固定模拟 Worker 消费有界队列，执行前获取加权资源许可。回调通过持久运行记录核对物理任务身份，工作流查询执行器并校验产物，不信任回调结论。

HTTP 测试提交四个任务并验证结果，原场景测试保留确定性资源重叠、重复回调及重放验证。执行器仍是内存模拟器，无真实 GPU、分布式资源分配或跨进程外部执行恢复保证。工作流超时不代表外部执行已停止。
