# StepHarbor、LangGraph 与 River OSS 的 PostgreSQL 实测

[English](README.md)

在同一 PostgreSQL 实例上，StepHarbor 的封闭计算图在两类拓扑中都更快。计时范围从提交
开始，到读回持久结果结束。

| 用例 | StepHarbor 默认配额 | StepHarbor 并行配额 | LangGraph |
| --- | ---: | ---: | ---: |
| 32 节点链式 DAG | 12.29 ms | 12.74 ms | 69.35 ms |
| 128 节点扇出汇聚 DAG | 37.43 ms | 36.37 ms | 118.97 ms |

表格取七轮中位数的中位数。按轮配对计算，LangGraph 的耗时分别是默认配额下
StepHarbor 的 5.71 倍和 3.23 倍。两类图和两种配额下，StepHarbor 都是七轮更快。

## 单任务结果延迟

| 用例 | StepHarbor | River OSS |
| --- | ---: | ---: |
| 单生产者、单任务在途 | 2.96 ms | 249.90 ms |

每个任务将输入整数加一。调用方读回并校验持久结果后再提交下一项。River 在低积压时的
默认完成批次节奏使单条结果等待接近 250 ms。饱和吞吐需要单独的负载测试。
[River 批量完成实现](https://github.com/riverqueue/river/blob/v0.44.1/internal/jobcompleter/job_completer.go#L369-L401)

## 条件与测量口径

- StepHarbor 基于 [`51a3a2d`](https://github.com/liangyt123/stepharbor/commit/51a3a2d197d60fd0ee3fbe3245de7b3d6d72b65f)
  和 Go 1.25.0。LangGraph 为 1.3.1，PostgreSQL 检查点库为 3.2.1，使用 Python 3.12.14。
  River OSS 为 v0.44.1，使用 Go 1.25.0。
- 客户端在同一台 Linux amd64 主机上固定四个逻辑 CPU，处理器为 AMD EPYC 9V74。
  Go 使用 `GOMAXPROCS=4` 和 `GOGC=100`。三方使用同一 PostgreSQL 16.16 实例、
  独立 schema、32 个连接的池上限和同步提交。[数据库设置与镜像摘要](../results/cross-framework-postgres-settings.txt)
- DAG 用例执行相同的计算，并逐节点核对结果。StepHarbor 使用支持图租约与批量检查点的
  封闭单步 `workflow.Compute`。LangGraph 使用同步 `PostgresSaver`，计时包含
  `get_state` 读取持久终态。图租约和 super-step 检查点的恢复边界各有不同。
- StepHarbor 设 12 个 Worker，图内并行度上限为 12。默认全局配额是在途 2、数据库 1、
  CPU 1；并行配额是在途 12、数据库 12、CPU 4。LangGraph 最大并发为 12；River 设 12
  个 Worker，沿用默认领取与完成设置。
- DAG 各七轮，每轮预热一张、计时五张，轮换配置执行顺序。单任务各七轮，每轮预热八条、
  计时 30 条，两边交替执行。初始化、启动和输出校验在计时外。56 轮全部完成，共 630 个
  计时样本，CSV 保留轮次与执行顺序。[逐次计时 CSV](../results/cross-framework-postgres.csv)

运行环境与复现命令见 [English README](README.md#reproduce)。
