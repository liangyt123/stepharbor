# room-recommendation

**[在线预览架构文档](https://liangyt123.github.io/stepharbor/architecture-room-recommendation.html)** · [全部示例架构](https://liangyt123.github.io/stepharbor/architectures-zh.html)

本地重新生成（在仓库根目录执行）：`python3 scripts/generate-example-architecture.py --example room-recommendation`。生成后可在浏览器打开本地文件 `architecture/architecture.html`。在线预览对应官网最近一次成功发布的 main 版本；本地生成对应当前检出的源码。

启动初始化持久化 SQLite 示例数据，HTTP 请求触发同步候选查询。仅推荐候选，不占座、不锁定匹配对象、不建立通话。

```sh
go run ./examples/room-recommendation
curl -fsS 'http://127.0.0.1:8103/recommendations?language=en&topic=go'
go test ./examples/room-recommendation
```

Data directory: `ROOM_DIR`.
