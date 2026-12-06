# 插件

插件为可选的静态 Go 包，复用 StepHarbor 核心执行机制，不实现第二套调度器。核心不得反向依赖插件。

- [缓存插件](cache/README.md)：SWR、多级缓存、Ristretto、Redis 和版本化向量缓存。

- `matching`、`retrieval`：候选召回、精排与匹配组合。通用排序和相似度计算位于核心层 `src/rank`、`src/similarity`。
- [Executor](executor/README.zh-CN.md) 与 `artifact`：外部执行协议和不可变产物。

- [Optimizer](optimizer/README.md)：可选编排期连续执行策略，Core 校验提案并负责执行。

- [Admission](admission/README.md)：共享弹性网络通道与有界过载反馈。
- [Tuning](tuning/README.md)：复用 ConfigureWorker 的按角色持久化策略。
