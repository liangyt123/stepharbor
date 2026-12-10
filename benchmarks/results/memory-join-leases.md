# Memory FanOut 与 Search 批次租约

基线是 `7cfdd78`，Memory 子任务使用独立租约，并能合并重叠的完成写入。候选复用已有的图执行器。可安全重放且允许内联的 WaitAll 组在包含多个成员时只生成一个批次队列作业。父任务与组在同一事务中开始等待，检查点通过租约 fence 和组 revision 校验，再原子写入收据和末次唤醒事件。每组的子结果按输入顺序返回，增量收据保持完成顺序。

## 成对基准

两版使用同一份基准源码。Linux amd64，AMD EPYC 9V74，Go 1.25.0，固定 CPU 0–3，`GOMAXPROCS=4`，`GOGC=100`。两版都使用 12 个 Worker，每轮交替顺序，分别测五轮，每轮每项 16 次。表中是各版本的中位数。默认配额是在途 2、CPU 1、DB 1。并行配额是在途 12、CPU 4、DB 4。除标明四个生产者的行之外，所有场景都使用单个闭环生产者。四生产者场景的耗时是总墙钟时间除以完成组数，用于计算吞吐。每次回读并校验所有子结果与顺序。[原始样本](memory-join-leases.tsv)

| 场景 | 基线耗时 | 批次租约耗时 | 基线累计堆分配 | 候选累计堆分配 |
| --- | ---: | ---: | ---: | ---: |
| FanOut 128，默认配额 | 9.87 ms | 1.59 ms | 5.12 MB | 0.61 MB |
| FanOut 128，并行配额 | 6.64 ms | 1.07 ms | 3.81 MB | 0.61 MB |
| Search 三轮 × 64，并行配额 | 9.84 ms | 2.13 ms | 5.86 MB | 1.02 MB |
| FanOut 1，并行配额 | 0.274 ms | 0.273 ms | 0.103 MB | 0.104 MB |
| FanOut 2，并行配额 | 0.278 ms | 0.251 ms | 0.138 MB | 0.104 MB |
| FanOut 8，并行配额 | 0.605 ms | 0.299 ms | 0.284 MB | 0.125 MB |
| FanOut 32，并行配额 | 1.85 ms | 0.47 ms | 1.02 MB | 0.22 MB |
| FanOut 128，四个生产者 | 7.26 ms | 0.88 ms | 3.85 MB | 0.62 MB |
| FanOut 1,000，并行配额 | 61.20 ms | 6.32 ms | 30.03 MB | 5.03 MB |

旧路径包含父作业和每个成员的队列作业。128 成员对应 129 个队列作业，批次路径只保留父作业和批次作业两条记录。存储测试直接检查了单批队列记录数。单子任务在初筛中收益有限，最终保留逐任务提交。空任务对照每轮跑 6,000 次，两版累计堆分配中位数都约为 30.2 KB，P99 中位数为 5.87 和 5.31 ms。这个对照用于观察普通任务路径的变化。

## 检查点的布局实验

128 成员的旧路径分配剖析中，约 63% 的累计堆分配来自不可变索引插入调用链。去掉逐成员索引写入后，1,000 成员的新路径中，检查点链路仍占约 32% 的累计分配。针对成员槽位，另外比较了复制单个连续槽位数组与每 32 项分页、按触及页复制。双方各五轮，每轮每项 32 次。

1,000 成员时，分页原型的累计分配中位数从 5.04 MB 降到 4.14 MB。耗时只快了两轮，按配对计算的耗时变化中位数为 +2.6%。32 成员的配对耗时中位数也上升了 8%。交付采用连续槽位数组，原始样本保留分页对照。

## 正确性

Memory Store 的专项测试覆盖旧 fence、旧 revision、重复检查点回滚、结果的字节所有权、按完成顺序读取收据、取消和释放。在同一 Memory Store 上关闭并重开应用可接管未完成的批次，已写检查点的成员保留原结果。Search 的应用测试覆盖跨轮顺序和暂时失败后的重试。Memory 的生命周期绑定进程。

## 复现

两个 checkout 都使用候选版的 `benchmarks/step/benchmark_test.go`，各自在模块根目录编译测试二进制。

```bash
go test -c -o /tmp/memory-join-candidate.test ./benchmarks/step
export GOMAXPROCS=4 GOGC=100
for round in 1 2 3 4 5; do
  if (( round % 2 )); then
    variants=(base candidate)
  else
    variants=(candidate base)
  fi
  for variant in "${variants[@]}"; do
    taskset -c 0-3 "/tmp/memory-join-$variant.test" -test.run '^$' \
      -test.bench '^Benchmark(SpawnJoin|SearchRounds|SpawnJoinScale)$/^memory$' \
      -test.benchtime=16x -test.benchmem
  done
done
```
