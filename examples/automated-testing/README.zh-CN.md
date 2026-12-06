# 自动化测试服务

[English](README.md)

启动本地常驻测试平台，初始化 standard、transient、regression、outage 四种测试套件，不主动运行测试。AUTOTEST_DIR 指定工作流数据库与证据目录。

```sh
go run ./examples/automated-testing
curl -fsS http://127.0.0.1:8095/suites
curl -fsS http://127.0.0.1:8095/runs -H 'Content-Type: application/json' -d '{"id":"release-1","suite":"standard","revision":"commit-001"}'
curl -fsS http://127.0.0.1:8095/runs/release-1
go test -v ./examples/automated-testing
```

新版本使用新运行 ID。相同重试返回 202，冲突身份返回 409。查询进行中返回 202，终态返回 200；完成后包含放行决策及证据报告。正常套件执行 14 次，瞬态故障套件执行 15 次（复测一次），断言失败与持续故障阻止后续阶段。套件定义快照与版本通过 SubmitSQL 原子入队。

复用 Search 的阶段推进、有界重试与汇聚。执行器通过本地 HTTP 校验整数解析，不执行真实 CI 命令；其执行账本仍在内存，工作流和产物持久化，但不保证跨进程崩溃的外部 exactly-once 恢复。无真实部署、鉴权或任意命令执行。保留原有多后端测试。
