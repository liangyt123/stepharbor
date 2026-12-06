# 插件

插件为可选的静态 Go 包，复用 StepHarbor 核心执行机制，不实现第二套调度器。核心不得反向依赖插件。

- [缓存插件](cache/README.md)：SWR、多级缓存、Ristretto、Redis 和版本化向量缓存。
