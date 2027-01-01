# Cache 插件：按业务需求选择

[English](README.md)

先选择业务行为，再选择已有入口。不必先学习缓存底层机制。自定义读穿或单个活跃资源使用根包 `github.com/liangyt123/stepharbor/plugins/cache`；已有存储方案直接使用对应后端或预设。当前没有自动选择所有后端的统一默认构造器。

| 业务需求 | 推荐入口 | 必要选择 |
|---|---|---|
| 本地普通数据，自己读写 | `ristretto.New` | 正数成本预算；字符串键、单位成本和 TTL 有默认值 |
| 本地查询结果，自动加载、可选后台刷新 | `ristretto.NewScopedLoader` | 加载函数、作用域及键编码、TTL、容量预算 |
| Redis 共享读穿缓存 | `redis.New` + `WithLoad` | Redis 客户端、加载函数、缓存资格、前缀 |
| 多级批量加载 | `cache.NewBatchReader` with `cache.ScopedKey` | 权威批量加载函数、各级缓存 |
| 已有值存储，需要自定义读穿 | `cache.BindReader` | Load 和存储 Lookup/Fill 策略 |
| 复用单个解释器、模型会话等活跃资源 | `cache.BindReader` + Release | 加载与释放函数 |
| 带版本的 float32 向量列表 | `vectors.VersionedVectors` | 带版本的加载函数、容量预算 |

表中子包名称是导入路径简写，实际 Go 包名分别为 `ristrettostore`、`rediscache` 和 `cacheplugin`。ScopedLoader 已经组合 SWR 和并发加载合并，不要再手工组合一遍。

## 普通数据缓存

普通本地值直接使用已有 Store，不需要先创建 Pool、再绑定 Region。内置 string 键只需提供正数成本预算：

```go
// 导入 ristrettostore "github.com/liangyt123/stepharbor/plugins/cache/ristretto" 和 fmt。
// 在返回 error 的函数中：
c, err := ristrettostore.New(ristrettostore.Config[string, int]{
    MaxCost: 100,
})
if err != nil {
    return err
}
defer c.Close()
c.Put("answer", 42)
if value, hit := c.Get("answer"); hit {
    fmt.Println(value)
}
c.Delete("answer")
```

默认硬 TTL 一分钟、每个值成本 1、接纳计数器 20000、缓冲参数 64。MaxCost 限制主存储的成本，默认按条目单位计费，不是总内存或实时条数的严格上限；现有短时影子缓存也保留有限条目。变长数据应指定 Cost，其他键类型（含自定义 string 类型）须指定 Key；按需覆盖 TTL 和高级调优参数。Put 是尽力写入，异步接纳与淘汰可能造成未命中。所有请求复用同一 Store，停止使用者后关闭。参见[默认配置契约测试](ristretto/defaults_test.go)。只有多个类型命名空间需要共享预算时才使用 NewPool + BindRegion，参见 [Region 测试](ristretto/region_test.go)。不增加新的后端或包装层。

查询结果使用 [ScopedLoader](ristretto/loader.go)，提供形如 `func(context.Context, S, []K) (map[K]V, error)` 的加载函数。不需要版本或租户时使用固定作用域，例如整数 0。配置唯一键编码、正数软 TTL 和 MaxCost；HardTTL 为零时默认一分钟，实际硬 TTL 必须大于软 TTL；Cost 默认每条为 1，NumCounters 和 BufferItems 省略时使用统一默认值。[实际测试](ristretto/loader_test.go) 展示 Get/GetMany 及错误处理。后台刷新需要显式 Start(ctx)，或在 App.Start 前通过 App.Use 配合 WithComponent(lifecycle.Manage(...)) 注册；仅构造不会启动刷新。停止使用者后 Close。统一使用 `cache.ScopedKey`；默认缺失结果是错误，`WithMissingZero[S, K, V](true)` 启用负缓存，`WithMissingZero[S, K, V](false)` 可覆盖预设并恢复严格错误语义。不要用于可关闭的活跃资源。

Redis 共享缓存使用 [New](redis/loader.go)，提供已有客户端和缓存资格谓词；非空客户端须配置 WithPrefix。单键读穿使用 `WithLoad(load)`；批量缓存层直接使用 `Tier()`，不配置单键加载函数，由 BatchReader 负责权威加载。默认 TTL 一分钟，缓存操作超时 25ms，键限制 128 字节、值限制 16KiB。nil 客户端只禁用缓存，不禁用加载。参见 [Redis 测试](redis/loader_test.go)。需要多级批量缓存时通过已有 Tier 和 [BatchReader](batch.go) 组合，不自行实现调度或包装层。

## 自定义策略及活跃资源

普通 Reader 不自动创建存储。提供 Lookup、Load、Fill，可选 Delete；不提供 Lookup/Fill 时只执行权威加载函数。Get 直接返回普通值，Load 用于预热，Use 只消费命中而不触发加载，Delete 调用配置的删除策略，未配置则报错。普通 Reader 不拥有外部存储，Close 不负责关闭该存储。

需要保持一个会话时，使用相同的泛型入口，通过 Release 选择受管资源模式：

```go
reader := cache.BindReader(cache.ReadPolicy[struct{}, *Session]{
    Load:    openSession,
    Release: (*Session).Close,
})
```

这里 Session 和 openSession 是业务定义。完整可运行例子（含导入、加载、借用、删除、关闭和错误处理）见 [ExampleBindReader_managed](example_test.go)。从模块根目录执行：

```sh
go test ./plugins/cache -run '^ExampleBindReader_managed$'
```

受管模式由 Reader 拥有一个 Key 和一个资源，禁止额外 Lookup/Fill/Delete 策略，禁止 Get 返回裸引用。Load 初始化，Use 独占借用，未命中不会加载；Delete 等待使用结束后释放。切换 Key 前先 Delete，避免同时存在两个资源。加载失败由加载函数清理部分资源，成功但取消则由 Reader 释放；Close 前停止使用者并取消正在进行的加载。回调不能持有逃逸的资源引用或重入 Reader。常驻进程应绑定长期生命周期，而不是短请求的 Context。Lean CLI 和 MCP 复用该策略。

## 向量缓存预设

```go
loader, err := cacheplugin.VersionedVectors(
    runtime.Resources(), 32<<20, loadVectors,
)
```

导入 `github.com/liangyt123/stepharbor/plugins/cache/vectors`。加载函数签名为 `func(context.Context, int, []string) (map[string][][]float32, error)`，整数为版本，字符串为列表 ID。结果不可变，缺失列表作为空值缓存。更新数据时发布新版本。默认软 TTL 一分钟、硬 TTL 五分钟，预算估算向量负载而非进程总内存。通过 App.Use 配合 WithComponent(lifecycle.Manage(...)) 或 engine.WithManaged 注册；停止使用者后 Close。新鲜命中不获取数据库许可，前后台加载共享指定的资源协调器。nil 协调器仅禁用额外通道。参见 Postmatch 示例。需要时用 WithTTL、WithStoreConfig、WithLoaderOptions 调整预设；显式刷新率 0 禁用陈旧命中的刷新采样。

## 高级扩展

仅在现有入口不能表达实际需求时使用 [SWR](swr.go)、[BatchReader](batch.go)、[Group](flight.go) 和底层存储。只配置业务真正需要的差异；学习层次不是运行时包装层。TTL、成本预算不保证进程总内存上限。自动刷新普通值与释放活跃资源是不同语义，不能混用。

### 可选多级缓存

业务 `GetMany(ctx, scope, keys)` 不变。使用 `ristrettostore.WithTiers(tier)` 配置 ScopedLoader，向量预设通过 `cacheplugin.WithLoaderOptions(ristrettostore.WithTiers(tier))` 透传。Tier 使用 `cache.ScopedKey[S,K]`，类型参数由编译器推断；无法从参数推断的其他策略须显式指定类型参数。`WithCacheError[S,K,V](observe)` 观察可恢复的缓存故障。空 Tier 列表清除预设层级。各层独立负责 TTL 和生命周期，仅适用于版本化不可变值或接受独立过期的业务。刷新绕过下级读取，命中下级缓存不占用数据库许可。

### Python 内容缓存

在受信任的本地工作区使用 Python 3.11+，完整示例见 [Python content middleware](README.md#python-content-middleware)。同一缓存工作区内，`artifact` 对同一输出路径的写入跨进程串行，包括不同输入和缓存命中。共享路径上的文件以后写入的结果为准；需要同时保留多个结果时使用不同路径。回调必须在返回前写完，不得重入缓存；不要把符号链接作为输出文件，也不要从缓存之外并发写入同一输出。

即使节点名和输入相同，JSON 结果和文件产物也分别缓存。底层查询可向 `cache.key` 传入 `representation="value"` 或 `representation="artifact"`。旧结果未标明类型，升级后首次使用会重算；原文件及任务认领记录不会删除，不带类型的任务键保持不变。
