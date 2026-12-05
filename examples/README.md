# Examples / 示例索引

Each example demonstrates a distinct reusable computation pattern. Diagrams and bilingual run instructions live in its README.

每个示例验证不同的通用计算范式，目录 README 包含中英文、架构图、运行方式、预期结果和能力边界。

| Example / 示例 | Pattern / 计算范式 | Entry / 入口 |
|---|---|---|
| [Typed workflow / 类型化工作流](quickstart/README.md) | 输出 Hello, StepHarbor! 与 Hello, world!。 | `纯 Go 类型化流程：清理输入并选择已声明的分支，不需要数据库、队列或外部服务。` |
| [Room recommendation / 房间推荐](room-recommendation/README.md) | 输出示例数据中两间有空座的排序房间。 | `从小型目录按语言与主题召回，以人气粗排，再按实时空座和延迟精排。` |
| [Voice matching / 语音匹配](voice-matching/README.md) | 示例中 Lin 与 Riley 匹配。 | `过滤不可用、语言不互补及双向拉黑的候选人，选择等待时间最长的兼容对象。` |
| [Activity task / 活动任务](activity-task/README.md) | Lin 两次请求只获得一次积分；Sam 未达标。 | `持久化工作流检查目标，达标后用分组事务 Effect 发放 100 积分，以活动与参与者的组合主键保证重复请求不重复发放。` |
| [AI Agent Harness / 智能体执行框架](agent-harness/README.md) | 集成测试覆盖审批、拒绝、超时、重启与重复工具回执。 | `模型提出动作，工作流执行白名单、最大轮次限制和发布前人工审批；模拟工具通过持久回执实现幂等。` |
| [Durable review / 持久化审批](durable-review/README.md) | 按下方多终端命令验证批准、拒绝和超时。 | `Worker 提交异步审批，持久化回调 key 与截止时间，重启后继续等待事件或超时。` |
| [Postmatch / 帖子匹配](postmatch/README.md) | 通过预置人物和模拟模型服务生成持久化帖子处理结果。 | `对帖子做规范化、审核、内容理解、人物召回与精排，再生成决策、执行互动并完成任务。` |
| [Voice room / 语音房](voice-room/README.md) | 测试覆盖并发预留、重复请求、取消、超时与重启。 | `推荐房间，原子预留兼容配对和两个座位，等待双方加入，离开时释放容量并发放积分。` |
| [Scientific discovery / 科学发现](scientific-discovery/README.md) | 多轮场景：10 次实验、最优参数 7、误差 0，重放不重复结算。 | `单轮并行实验与四轮自适应搜索，复用 Rank、Budget、HTTP Executor 与不可变 Artifact。` |
| [Market intelligence / 新闻舆论影响分析](market-intelligence/README.md) | 9 次评价，虚构利好/利空/不确定案例，同源去重并排除未来证据。 | `按决策时点将新闻映射到公司暴露关系，分三轮分析直接影响、反证与预期差。` |
| [Auto optimizer / 自动性能优化](auto-optimizer/README.md) | 每组验证 48 个结果并报告实测吞吐量最高的候选配置。 | `两轮搜索依次实测五组 SQLite 工作流配置，对比 Auto、Latency、Throughput 并探索并发数。` |
| [Deep research / 递归深度研究](deep-research/README.md) | 深度 2、四个有序叶子，首次 Spawn 后重建 Plan。 | `根任务拆分两个子问题，每个子问题再拆成两个叶子；仅一个递归子 Worker 也必须能完成，不能阻塞等待自己的子任务。` |
| [Streaming ETL / 流式数据处理](streaming-etl/README.md) | 校验每条转换结果、精确聚合、显式背压和内存许可释放。 | `有界源窗口向持久化工作流投递数据，通过批量类型化 Operation 转换；三段负载共用一个 Worker 服务。` |
| [Multi-agent review / 多智能体协作](multi-agent/README.md) | 两轮四次审核，正确性与回滚反馈落实后达成共识。 | `两个确定性审核角色独立评价发布方案，返回反馈并迭代，直到全部通过或达到搜索上限。` |
| [Model training / 模型训练调度](model-training/README.md) | 验证稳定提交 key、重复回调、许可释放、Artifact 校验与最佳模拟损失。 | `四个模拟异步训练任务持久化回调等待；加权资源预算允许估算 8 GiB 容量内同时运行两个 4 GiB 任务。` |

See [scenario validation / 场景验证](SCENARIOS.md), [performance / 性能说明](PERFORMANCE.md) and [architecture / 总架构](../ARCHITECTURE.md). Use disposable databases only; tests may drop example tables.

仅使用专用测试数据库，测试可能删除示例表。
