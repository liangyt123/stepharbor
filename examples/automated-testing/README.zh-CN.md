# 自动化测试服务

**[在线预览架构文档](https://liangyt123.github.io/stepharbor/architecture-automated-testing.html)** · [全部示例架构](https://liangyt123.github.io/stepharbor/architectures-zh.html)

本地重新生成（在仓库根目录执行）：`python3 scripts/generate-example-architecture.py --example automated-testing`。生成后可在浏览器打开本地文件 `architecture/architecture.html`。在线预览对应官网最近一次成功发布的 main 版本；本地生成对应当前检出的源码。

[English](README.md)

启动本地常驻测试平台，初始化 standard、transient、regression、outage 四种测试套件，不主动运行测试。AUTOTEST_DIR 指定工作流数据库与证据目录。

```sh
go run ./examples/automated-testing
curl -fsS http://127.0.0.1:8095/suites
curl -fsS http://127.0.0.1:8095/runs -H 'Content-Type: application/json' -d '{"id":"release-1","suite":"standard","revision":"commit-001"}'
curl -fsS http://127.0.0.1:8095/runs/release-1
go test -v ./examples/automated-testing
```

新版本使用新运行 ID。相同重试返回 202，冲突身份返回 409。查询进行中返回 202，终态返回 200；完成后包含放行决策及证据报告。正常套件执行 14 次，瞬态故障套件执行 15 次（复测一次），断言失败与持续故障阻止后续阶段。套件定义快照与版本通过 Submit + gormqueue.Write 原子入队。

HTTP 服务使用 DAG 的阶段依赖、有界重试与汇聚；旧 Search 策略位于 `strategy_test.go`。执行器通过本地 HTTP 校验整数解析，不执行真实 CI 命令；其执行账本仍在内存，工作流和产物持久化，但不保证跨进程崩溃的外部 exactly-once 恢复。无真实部署、鉴权或任意命令执行。保留原有多后端测试。

### DAG 执行

HTTP 服务改用原生 DAG 管理测试用例、重试资格和发布门禁。仅已确认的基础设施故障且阶段允许重试时，才执行重试节点；失败门禁阻止下游测试。HTTP 报告仍只计算真实尝试次数（标准 14、瞬时故障 15），不计跳过的占位节点。请求与固定的测试套件快照在同一事务提交。保留旧 Search 场景测试；旧版运行记录不会自动迁移，请使用新的 AUTOTEST_DIR。
