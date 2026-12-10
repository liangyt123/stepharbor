# 可复现性能基准

[English](README.md)

本目录与生产运行时代码隔离，测量 StepHarbor 对外提供的应用路径。基准专用数据库依赖不会进入框架生产 API。

## 当前状态

[PostgreSQL 跨框架实测](cross-framework/README.zh-CN.md)包含与 LangGraph 的封闭 DAG 对照、与 River OSS 的单任务延迟对照，并提供负载边界、固定版本的驱动和原始样本。开放环负载、真实子进程强杀恢复及这些工作负载的数据库服务端分析仍属于后续工作。

## 当前工作负载

Go 基准位于 `step/benchmark_test.go`。

| 基准 | 变体 | 测量内容 | 必须说明的边界 |
|---|---|---|---|
| `BenchmarkSingleTask` | Memory 和 PostgreSQL；Worker 数量 1/4/8/12/24；Memory 下测试 no-op/CPU/定时等待 I/O | 单任务提交、执行、等待结果的完整路径 | 当前为闭环生产者；定时等待不是真实网络 I/O |
| `BenchmarkWorkflow` | Memory 和 PostgreSQL；三个串行阶段；12 Worker | 三阶段工作流端到端耗时 | 包含每个阶段的检查点和结果读取 |
| `BenchmarkBatch` | Memory 和 PostgreSQL；批次大小 1/16/64/128；12 Worker | `SubmitBatch` 到任务完成及结果读取的完整生命周期 | 测量完整批次生命周期，不是单纯入队耗时 |
| `BenchmarkSpawnJoin` | Memory、PostgreSQL 和 Redis，128 个 `workflow.Compute` 子任务，默认及并行配额 | 通过 `FanOut` 提交、执行、汇聚并读取有序结果 | 单个闭环生产者，12 个 Worker。并行配置使用 12 个在途额度、4 个数据库额度和 4 个 CPU 额度。 |
| `BenchmarkSpawnJoinScale` | Memory，1 至 1,000 个 `workflow.Compute` 子任务 | 不同组规模下 FanOut 的耗时与分配量 | 使用并行配额和单生产者，128 子任务另测四个并发生产者 |
| `BenchmarkSearchRounds` | Memory、PostgreSQL 和 Redis，三轮，每轮 64 个 `workflow.Compute` 子任务 | 通过 `BindSearch` 执行持久汇聚和轮次检查点 | 单个闭环生产者，12 个 Worker，12 个在途额度、4 个数据库额度和 4 个 CPU 额度。 |
| `BenchmarkDAG` | Memory、PostgreSQL 和 Redis；链式/扇出；10/100/500 节点；静态及 Append/Seal | 图准入、调度和结果物化 | `GraphHandle.Await` 在 Memory 下等待提交通知，在 PostgreSQL 和 Redis 下每 100 ms 轮询运行计数。API 耗时包含最终快照和结果读取。 |
| `BenchmarkDAGCompute` | Memory、PostgreSQL 和 Redis，使用 `workflow.Compute`，链式及扇出，32/128/500 节点 | 可使用图租约的封闭图端到端执行 | 单个生产者，12 个 Worker，默认资源配额 |

使用 `STEPHARBOR_REDIS_TEST_ADDR` 指向可销毁的 Redis 单实例。[Redis 租约结果](results/redis-leases.md)和 [Memory 批次执行结果](results/memory-batches.md)包含配对基准和复现命令。[Memory FanOut 结果](results/memory-join-leases.md)记录组大小与生产者并发的对照。

Memory 是进程内原生事务存储，可用于测量进程内调度和编解码开销，但它**不是持久化后端**。不得将 Memory 数据与 River 或 LangGraph 的 PostgreSQL 持久化结果当作相同可靠性保证进行比较。

PostgreSQL 基准通过 `STEPHARBOR_POSTGRES_TEST_DSN` 连接专用、可销毁的数据库。连接池最大连接数和空闲连接数均设为 32；每次运行使用独立表前缀，并在清理时删除这些表。**不要将基准指向生产数据库。**

每轮最多 100 个操作时逐个采样，更长的测试每 4 个操作采样一次。样本达到 1,000 个才报告 P50/P95/P99。批次的延迟分位数表示整个批次的完成延迟。`-benchmem` 提供每次操作的分配次数和分配字节数。

当前所有负载测试均为闭环模式：每个生产者等待当前提交操作完成后才提交下一个操作。这适合饱和度和服务时间对比，但不能测量固定开放环到达速率下的队列增长。不得将其表述为开放环容量测试。

## 运行基线

PR 运行 Memory 冒烟用例和定向正确性测试。开发期间在本地运行基准。GitHub Actions 的重复测量和 Profile 通过手动触发运行。

在仓库根目录执行。

```bash
# Memory 单任务扩展性；每个样本固定执行 10,000 次。
go test -run '^$' -bench '^BenchmarkSingleTask$/memory' \
  -benchmem -benchtime=10000x -count=5 ./benchmarks/step

# PostgreSQL 持久化单任务扩展性。
STEPHARBOR_POSTGRES_TEST_DSN='postgres://...' \
  go test -run '^$' -bench '^BenchmarkSingleTask$/postgres' \
  -benchmem -benchtime=10000x -count=5 ./benchmarks/step

# 三阶段工作流。
STEPHARBOR_POSTGRES_TEST_DSN='postgres://...' \
  go test -run '^$' -bench '^BenchmarkWorkflow$' \
  -benchmem -benchtime=5000x -count=5 ./benchmarks/step

# 批次生命周期。每次迭代处理 batch_size 个任务，终态结果会保留到 App 关闭，
# 因此应使用较小迭代次数。
STEPHARBOR_POSTGRES_TEST_DSN='postgres://...' \
  go test -run '^$' -bench '^BenchmarkBatch$' \
  -benchmem -benchtime=20x -count=5 ./benchmarks/step

# DAG。500 节点场景每个样本只运行一张图是有意设计。
STEPHARBOR_POSTGRES_TEST_DSN='postgres://...' \
  go test -run '^$' -bench '^BenchmarkDAG$' \
  -benchmem -benchtime=1x -count=5 ./benchmarks/step
```

辅助脚本会记录精确版本和机器/运行时设置：

```bash
# 原始输出写入被 .gitignore 排除的 benchmark-results/。
STEPHARBOR_BENCH_REGEX='BenchmarkSingleTask/memory/workers=12/workload=noop' \
  STEPHARBOR_BENCHTIME=10000x STEPHARBOR_BENCH_COUNT=5 \
  bash scripts/run-benchmarks.sh

# 对一个基准用四个独立进程分别采集 Profile。
STEPHARBOR_BENCH_REGEX='BenchmarkSingleTask/memory/workers=12/workload=noop' \
  STEPHARBOR_PROFILE_BENCHTIME=10000x \
  bash scripts/profile-benchmarks.sh
```

首次冒烟测试可对 DAG 使用 `-benchtime=1x`，对 Batch 使用 `-benchtime=10x`。不要给所有工作负载设置相同迭代次数：128 项批次和 500 节点图的成本远高于单个 no-op 任务。

## 大规模 DAG 实验

`benchmarks/dagscale` 用压缩稀疏行（CSR）表示邻接关系，用整数记录剩余依赖。
节点执行空任务，测试规模为 1 万、10 万和 100 万。

```bash
GOMAXPROCS=4 go test -run '^$' -bench . -benchmem -benchtime=1x ./benchmarks/dagscale
GOMAXPROCS=4 go test -run '^$' -bench '^BenchmarkDAG$/^memory$' -benchmem \
  -benchtime=1x ./benchmarks/step
```

| 基准 | 计时范围 |
| --- | --- |
| `BenchmarkGraphBuild` | 生成确定性的边并构建邻接表和依赖计数。 |
| `BenchmarkDependencyRelease` | 按拓扑序遍历已完成节点并更新直接下游。计时前恢复计数。 |
| `BenchmarkReadyScheduling` | 初始化工作计数，每轮放行并完成最多 64 个节点，然后释放依赖。覆盖单 FIFO 和轮转的 16 个 FIFO 队列，用位集合跳过空队列。 |

拓扑包括链式、扇出、扇入、分层（每节点 2 个父节点）、较密分层（16 个父节点）、
固定种子的稀疏随机图、跨分区图和多独立运行。多独立运行按整条 1,000 节点链分配，
以保留工作流边界。调度基准记录节点数、边数、跨队列边、单位任务的关键路径长度、
峰值就绪数、峰值在途数和模拟轮数。

模拟在单进程内同步推进，每批任务立即完成。队列数量用于研究任务划分。计时范围
覆盖进程内调度逻辑。真实 Worker、持久化、跨机器传输和故障恢复需要独立实验。
百万节点属于模拟规模。真实的静态图和动态 Append/Seal 仍通过上述 StepHarbor
Memory benchmark 在现有图容量限制内验证。

邻接采用 CSR，依赖释放采用拓扑调度的 ready/done 思路。
[SciPy CSR](https://docs.scipy.org/doc/scipy/reference/generated/scipy.sparse.csr_matrix.html) · [CPython graphlib](https://docs.python.org/3/library/graphlib.html)

## PR 59 的 Memory DAG 实测结果

500 节点的测试比较 PR 所基于的 `main` 提交 `0f36e48` 与 PR 版本 `c84267d`。两边使用同一份 `BenchmarkDAG` 源码、12 个 Worker 和两个闭环生产者。每个样本完成 10 张图，交替运行七对，下表取中位数。两版本使用同一台 Linux/amd64 主机（AMD EPYC 9V74），Go 1.25.0，绑四个逻辑 CPU，`GOMAXPROCS=4`、`GOGC=100`、`GOMEMLIMIT=5GiB`。

| 500 节点用例 | 吞吐量，`main` → PR（张图/秒） | 每张图累计分配，`main` → PR（MiB） |
| --- | ---: | ---: |
| 静态链 | 3.36 → 18.74（5.57 倍） | 309.80 → 23.36 |
| 静态扇出后汇聚 | 3.74 → 19.52（5.22 倍） | 281.50 → 24.00 |
| 动态链，分批追加并封图 | 3.21 → 18.94（5.89 倍） | 320.08 → 24.15 |

测量覆盖准入、执行、等待和结果读取。基线每 100 ms 轮询，PR 对 Memory DAG 使用提交通知。这组数字衡量公共 API 路径的累计收益。每张图累计分配来自 `-benchmem`，每轮样本数不足以报告尾延迟。[500 节点复现命令](README.md#memory-dag-results-from-pr-59)

邻接页专项实验比较 `fc73ffe` 与 `0c6c009`。10 万节点用例运行实际的 Memory DAG 路径，采用临时测试上限、8 个 Worker、图内并发 32、完成批次 8 和批次等待 500 µs。每种拓扑交替跑三对。生产单图上限为 1,000 节点。

| 10 万节点用例 | 峰值 RSS，基线 → 候选 | 端到端耗时，基线 → 候选 |
| --- | ---: | ---: |
| 分层 | 570.89 → 397.64 MiB | 8.007 → 7.442 秒 |
| 宽扇出 | 432.52 → 361.07 MiB | 6.483 → 6.240 秒 |
| 高扇入 | 444.15 → 373.91 MiB | 6.844 → 6.818 秒 |

1,000 节点的两种拓扑各跑了 21 对，耗时差异较小。宽扇出按轮配对的耗时比中位数慢 2.5%。10 万节点表衡量邻接页改动的增量收益。[原始样本](results/pr-59.tsv)同时包含两组对照和大图初筛。[GitHub 基准冒烟检查](https://github.com/liangyt123/stepharbor/actions/runs/48477255458)在 `c84267d` 上每个用例运行一次，用于验证正确性。

## Profile 采集协议

`scripts/profile-benchmarks.sh` 只构建一次基准测试二进制，并在独立进程中分别采集：

- CPU：`-test.cpuprofile`
- Heap：`-test.memprofile`，分别检查 `alloc_space` 和 `inuse_space`
- Mutex：`-test.mutexprofile`，采样率设为 1
- Block：`-test.blockprofile`，采样率设为 1

较高的 Mutex/Block 采样率会带来插桩开销。这些运行只用于诊断，**不得将插桩运行的吞吐量作为未插桩基准结果**。对比热点和累计调用栈，然后在不启用 Profile 的情况下重新运行普通基准。

手动查看示例：

```bash
go tool pprof -top benchmark-results/profile-*/stepbench.test \
  benchmark-results/profile-*/cpu.pprof

go tool pprof -top -sample_index=alloc_space \
  benchmark-results/profile-*/stepbench.test \
  benchmark-results/profile-*/heap.pprof

go tool pprof -top -sample_index=inuse_space \
  benchmark-results/profile-*/stepbench.test \
  benchmark-results/profile-*/heap.pprof
```

数据库侧查询和锁证据仍可使用现有的 `scripts/profile-scenarios.sh`，它会输出 `SQL_PROFILE`、`SQL_HOTSPOT`、`SQL_SERVER_COUNTERS` 和 `SQL_WAIT_SAMPLES`。该场景分析脚本尚未接入本目录的新基准；针对这些精确基准用例的数据库查询/锁指标仍是明确缺口。

## 跨框架公平对比规则

以下规则用于比较同等保证下的性能。已发布的 PostgreSQL 测量记录了各实现的检查点和完成提交边界，并报告端到端结果。

1. 持久化工作负载必须使用相同 PostgreSQL 主版本、数据库实例、Schema 隔离、连接数限制、Payload 形状、Worker 数量和持久化边界。
2. StepHarbor Memory 结果必须单独分类。
3. River OSS 是后台任务队列。通过 River OSS 应用层组合实现的多阶段链必须标注为应用层组合，不能称为 River 原生工作流。River Pro 工作流/序列属于独立商业产品，不能冒充 OSS 结果。
4. River 版本必须固定到兼容仓库 Go 1.25 基线的版本。River v0.44.1 声明 `go 1.25.0`；不能在对比中静默升级工具链或 River 版本。
5. LangGraph 必须使用 PostgreSQL Checkpointer，并明确选择持久化模式。它在图 super-step 边界写入 Checkpoint；应匹配状态提交的数量和语义，而不只是 Python 节点数量。
6. 分别报告 Go/Python 运行时和驱动开销。Go 与 Python 的端到端栈对比，不等于证明某种图算法本身更快。
7. 发布原始输出、环境元数据、重复样本、方差、失败记录和精确命令。不得省略失败运行。

参考文档：

- [River 文档：事务式入队和批量插入](https://riverqueue.com/docs)
- [River 仓库与 OSS 功能集](https://github.com/riverqueue/river)
- [LangGraph 持久化](https://docs.langchain.com/oss/python/langgraph/persistence)
- [LangGraph Checkpoint 边界和持久化模式](https://docs.langchain.com/oss/python/langgraph/checkpointing)

## 恢复验证

仓库已有针对性正确性测试，包括：

- `TestCallbackSurvivesApplicationRestart`
- `TestLostLeaseDiscardsHandlerOutcome`
- `TestPersistenceFailureDoesNotInventSuccessOrRetry`

接受任何性能优化前，运行完整测试和 Race 检查：

```bash
go test ./...
go test -race ./...
```

这些测试不能替代计划中的子进程强杀/重启矩阵。基准套件不声称外部副作用 exactly-once：队列执行语义为 at-least-once，外部副作用仍需要幂等或对账。

## 优化验收标准

每项拟议优化必须保留：

- 基线和候选提交 SHA；
- 相同机器、Go 版本、`GOMAXPROCS`、数据库版本及连接池设置；
- 至少五轮未插桩吞吐量和延迟样本；
- 分开采集的 CPU、Heap、Mutex 和 Block Profile 证据；
- 适用时的数据库查询/锁证据；
- `go test ./...`、`go test -race ./...` 及相关重启/故障测试结果；
- 所有性能回退、不支持后端和未运行对比的说明。

不得仅因 Profile 看起来可疑就修改生产代码。先复现热点，再只改变一个变量，并重新运行相同工作负载。
