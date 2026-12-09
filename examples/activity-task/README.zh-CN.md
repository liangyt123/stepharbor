# 活动积分服务

**[在线预览架构文档](https://liangyt123.github.io/stepharbor/architecture-activity-task.html)** · [全部示例架构](https://liangyt123.github.io/stepharbor/architectures-zh.html)

本地重新生成（在仓库根目录执行）：`python3 scripts/generate-example-architecture.py --example activity-task`。生成后可在浏览器打开本地文件 `architecture/architecture.html`。在线预览对应官网最近一次成功发布的 main 版本；本地生成对应当前检出的源码。

[English](README.md)

启动本地常驻 HTTP 服务。初始化 SQLite、launch-week 活动和 Lin/Sam 演示参与者，不自动提交业务任务。进度记录与任务原子入队；达标后复用分组 SQL Effect 发放一次 100 积分。进度由演示客户端提供，不代表生产环境真实行为统计。

```sh
go run ./examples/activity-task
curl -fsS http://127.0.0.1:8093/activities/launch-week/progress -H 'Content-Type: application/json' -d '{"id":"p1","participant":"lin","completedActions":3}'
curl -fsS http://127.0.0.1:8093/progress/p1
curl -fsS http://127.0.0.1:8093/activities/launch-week/participants/lin/points
go test -v ./examples/activity-task
```

ACTIVITY_DB 指定数据库。相同进度重试复用原任务，冲突 ID 返回 409；未完成状态返回 202。不同进度 ID 也不会重复发放同一活动奖励。新增 HTTP 请求测试，原有 SQL 多后端场景与压测保留。仅本地演示，无真实鉴权与行为数据验证。
