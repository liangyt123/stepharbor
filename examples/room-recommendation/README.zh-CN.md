# room-recommendation

启动初始化持久化 SQLite 示例数据，HTTP 请求触发同步候选查询。仅推荐候选，不占座、不锁定匹配对象、不建立通话。

```sh
go run ./examples/room-recommendation
curl -fsS 'http://127.0.0.1:8103/recommendations?language=en&topic=go'
go test ./examples/room-recommendation
```

Data directory: `ROOM_DIR`.
