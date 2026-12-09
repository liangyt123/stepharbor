# 群聊消息服务

**[在线预览架构文档](https://liangyt123.github.io/stepharbor/architecture-group-chat.html)** · [全部示例架构](https://liangyt123.github.io/stepharbor/architectures-zh.html)

本地重新生成（在仓库根目录执行）：`python3 scripts/generate-example-architecture.py --example group-chat`。生成后可在浏览器打开本地文件 `architecture/architecture.html`。在线预览对应官网最近一次成功发布的 main 版本；本地生成对应当前检出的源码。

[English](README.md)

启动本地 HTTP 服务，默认初始化 10,000 人静态演示群。SQLite 保存共享消息、成员、任务与唯一投递意图。启动创建表并在成员为空时初始化，不自动发送消息；已有数据库保留原成员规模。

```sh
go run ./examples/group-chat
curl -fsS http://127.0.0.1:8092/groups/demo/messages -H 'Content-Type: application/json' -d '{"id":"m1","seq":1,"from":1,"body":"Hello"}'
curl -fsS http://127.0.0.1:8092/messages/m1/status
curl -fsS 'http://127.0.0.1:8092/groups/demo/messages?user=1'
go test -v ./examples/group-chat
```

后续消息使用新 ID 与下一序号。CHAT_DB 指定数据库路径。发送接口在消息与任务原子提交后返回 202；状态接口未完成返回 202，完成返回 200 及汇聚结果。相同重试返回 202，冲突身份或序号返回 409。仅监听本地地址，信任演示调用方身份。

阅读 main.go（启动）、service.go（初始化及事务准入）、api.go（HTTP 请求）、store.go（业务规则）、fanout.go（有界分片）、api_test.go（请求及重开）、chat_test.go（底层重放与历史）。

框架提供持久分发、汇聚、SQL 原子提交和终态效果；业务管理身份、序列与成员。每片最多 500 人，一万人最多 20 个分片。投递意图不是设备 ACK。无真实 WebSocket、鉴权、动态成员或分布式序列分配。单进程串行准入；重开测试不是强杀测试。旧版非原子示例的孤立消息不自动修复。
