# Memory 自适应批量写入与图租约

基线为 `81b9d71`。基线与候选使用相同的基准源码，Go 1.25.0，AMD EPYC 9V74，Linux amd64。客户端固定在四个逻辑 CPU，`GOMAXPROCS=4`，`GOGC=100`。在同一 Memory 后端交替测五轮，每轮每项计时 16 次。表中延迟和累计堆分配分别使用各版本的中位数。[原始样本](memory-batches.tsv)

FanOut、Search 和封闭纯计算 DAG 都配置 12 个 Worker，每次一个闭环生产者。默认配额是在途 2、CPU 1、DB 1。并行配额是在途 12、CPU 4、DB 4。各 FanOut 和 Search 的子结果及顺序经过校验。DAG 性能基准核对结果数，定向回归另外核对父结果、失败传播、取消和恢复。

| 场景 | 基线耗时 | 候选耗时 | 基线分配 | 候选分配 |
| --- | ---: | ---: | ---: | ---: |
| FanOut 128，默认配额 | 10.01 ms | 9.68 ms | 5.12 MB | 5.11 MB |
| FanOut 128，并行配额 | 9.15 ms | 6.15 ms | 4.67 MB | 3.82 MB |
| Search 三轮 × 64，并行配额 | 14.11 ms | 9.56 ms | 7.10 MB | 5.86 MB |
| 32 节点链式 Compute DAG | 3.00 ms | 0.73 ms | 1.15 MB | 0.24 MB |
| 128 节点链式 Compute DAG | 10.41 ms | 2.36 ms | 4.71 MB | 0.85 MB |
| 500 节点链式 Compute DAG | 42.58 ms | 8.66 ms | 18.88 MB | 3.23 MB |
| 32 节点扇出汇聚 Compute DAG | 2.77 ms | 0.77 ms | 1.08 MB | 0.25 MB |
| 128 节点扇出汇聚 Compute DAG | 10.46 ms | 2.72 ms | 4.68 MB | 0.94 MB |
| 500 节点扇出汇聚 Compute DAG | 42.70 ms | 8.94 ms | 19.09 MB | 3.64 MB |

单图保持 128 节点时，连续执行 782 张独立链图，每轮合计 100,096 节点。配对运行三轮，按基准的 `ns/op × 782` 计算总计时，耗时从 **10.93 秒降到 2.67 秒**。进程峰值 RSS 中位数从 **358 MiB 降到 201 MiB**。结果在进程内保留到每轮结束。

Memory 的 FanOut 和 Search 保留独立子租约。自动模式下，最多两个并发完成请求走直接提交；额外请求进入已有 Worker 调度器并立即排空当前队列。合批落在一个允许回滚的 Memory 事务内。已封闭且可安全重放的 Compute DAG 复用图执行器，单次领取整张图，在图内推进依赖，并在原有分页状态中原子写回检查点。应用重开并继续使用同一个 Memory Store 时可以接管，进程退出会清空 Memory 状态。

混合基准里的 500 节点动态链耗时从 55.08 ms 变为 60.40 ms。将这项负载独立运行，每轮 32 张图，五轮中位数分别为 61.67 ms 和 60.66 ms，配对变化中位数为 -2.8%。原始表保留了两组对照。

## 复现

分别用基线和候选版本构建测试二进制 `/tmp/memory-base.test` 和 `/tmp/memory-candidate.test`。

```bash
go test -c -o /tmp/memory-candidate.test ./benchmarks/step
export GOMAXPROCS=4 GOGC=100
for round in 1 2 3 4 5; do
  if (( round % 2 )); then
    variants=(base candidate)
  else
    variants=(candidate base)
  fi
  for variant in "${variants[@]}"; do
    taskset -c 0-3 "/tmp/memory-$variant.test" -test.run '^$' \
      -test.bench '^Benchmark(SpawnJoin|SearchRounds|DAGCompute|DAG)$/^memory$' \
      -test.benchtime=16x -test.benchmem
  done
done
```

累计节点基准只选 `^BenchmarkDAGCompute$/^memory$/^chain$/^nodes=128$`，使用 `-test.benchtime=782x`，每个二进制单独采集进程峰值 RSS。
