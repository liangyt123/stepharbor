# Redis 批次租约和图租约基准

本轮对比本地基线 `e0c5085` 与加入 Redis 批次租约和图租约的代码。基线与候选由同一份 `benchmarks/step/benchmark_test.go` 编译，使用同一个通过本机回环访问的 Redis 7.4.2 实例，关闭 AOF 和 RDB。Go 版本为 1.25.0，AMD EPYC 9V74，客户端固定四个逻辑 CPU，`GOMAXPROCS=4`，`GOGC=100`。五轮交替运行，每轮每项计时八次，表中取各轮 `ns/op` 的中位数。[原始样本](redis-leases.tsv)

每个任务执行简单的 `workflow.Compute`。每个客户端只有一个闭环生产者，应用配置 12 个 Worker。默认资源为在途 2、CPU 1、DB 1，并行资源为在途 12、CPU 4、DB 4。FanOut 和 Search 校验所有子结果和输入顺序。DAG 使用默认配额并校验终态结果数。扇出图包含根节点、并行叶节点和最后的汇聚节点。

| 场景 | 逐任务租约 | 批次或图租约 | 加速 |
| --- | ---: | ---: | ---: |
| FanOut 128，默认配额 | 73.57 ms | 13.57 ms | 5.42× |
| FanOut 128，并行配额 | 33.84 ms | 10.98 ms | 3.08× |
| Search 三轮 × 64，并行配额 | 50.73 ms | 22.17 ms | 2.29× |
| 链式 DAG 32 | 35.24 ms | 4.92 ms | 7.16× |
| 链式 DAG 128 | 123.74 ms | 14.20 ms | 8.72× |
| 链式 DAG 500 | 482.08 ms | 53.24 ms | 9.05× |
| 扇出汇聚 DAG 32 | 28.13 ms | 5.16 ms | 5.45× |
| 扇出汇聚 DAG 128 | 108.53 ms | 15.92 ms | 6.82× |
| 扇出汇聚 DAG 500 | 401.74 ms | 56.97 ms | 7.05× |

默认配额下，FanOut 128 的客户端累计堆分配从 1.40 MB 降至 0.91 MB，分配次数从 17,118 降至 8,108。128 节点链的累计分配从 2.01 MB 降至 1.30 MB。这些值来自 `-benchmem`，仅覆盖 Go 客户端。

另用 Redis MONITOR 各跑一组工作负载确认脚本调用。128 子任务 FanOut 从 128 次子任务提交变为 1 次批次加载和 8 次批量检查点，批次工作本身另有一次完成提交。128 节点链从 128 次读取父依赖、127 次读取父结果及 128 次节点终态提交，变为 1 次图加载和 8 次批量检查点。计时期间关闭 MONITOR。检查点次数随工作负载、时间和结果字节数而变化。

## 复现

在基线和候选两个目录使用同一份候选版本的 `benchmarks/step/benchmark_test.go`。分别运行 `go test -c -o /tmp/redis-lease-base.test ./benchmarks/step` 和 `go test -c -o /tmp/redis-lease-candidate.test ./benchmarks/step`。将 `STEPHARBOR_REDIS_TEST_ADDR` 指向可销毁的本地 Redis，再以相反顺序交替运行两个二进制。

```bash
export STEPHARBOR_REDIS_TEST_ADDR=127.0.0.1:6379
export GOMAXPROCS=4 GOGC=100
for round in 1 2 3 4 5; do
  if (( round % 2 )); then
    variants=(base candidate)
  else
    variants=(candidate base)
  fi
  for variant in "${variants[@]}"; do
    taskset -c 0-3 "/tmp/redis-lease-$variant.test" -test.run '^$' \
      -test.bench '^Benchmark(SpawnJoin|SearchRounds|DAGCompute)$/^redis$' \
      -test.benchtime=8x -test.benchmem
  done
done
```
