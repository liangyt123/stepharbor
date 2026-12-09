# room-recommendation

**自动生成架构文档：** 在仓库根目录执行 `python3 scripts/generate-example-architecture.py --example room-recommendation`，打开本示例的 `architecture/architecture.html`。官网示例架构入口发布相同生成结果；不再维护手工图。

启动初始化持久化 SQLite 示例数据，HTTP 请求触发同步候选查询。仅推荐候选，不占座、不锁定匹配对象、不建立通话。

```sh
go run ./examples/room-recommendation
curl -fsS 'http://127.0.0.1:8103/recommendations?language=en&topic=go'
go test ./examples/room-recommendation
```

Data directory: `ROOM_DIR`.
