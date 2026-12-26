# System 1：一辆会在该停的时候停下的仓储小车

[English](README.md)

小车要走到一维货道的第 24 格，路上可能碰到挡板、丢帧或传感器失联。运行一次即可比较三种策略并自动重放核对。无需 ROS、模型、账号、数据库或硬件；首次 Go 构建仍需下载模块，依赖缓存齐全后可离线运行。

```sh
go run ./examples/robot-system1 -seed 7
go test -count=1 ./examples/robot-system1
go test -bench=BenchmarkPolicyTick -benchmem -run='^$' ./examples/robot-system1
```

| 相同场景（seed=7） | 反射策略 | 一直停车 | 不看观测一直前进 |
|---|---|---|---|
| 通畅 | 13 拍到站 | 不到站 | 12 拍到站 |
| 临时挡板 | 19 拍到站，零接触 | 不到站 | 接触挡板 1 次 |
| 间歇异常 | 23 拍到站，异常时零移动 | 不到站 | 4 个异常拍仍在动 |
| 第 4 拍起持续失联 | 在第 6 格停足余下 36 拍 | 一直停在起点 | 8 个异常拍仍在动 |

**为什么不总是选最快的？** 首次激活、停车后重新启动，均要求连续两个时刻有效且净空足够。净空收窄时每拍前进一格；太近、没有读数、过期、超前或读数越界时在当前拍停车。不允许靠重复旧时钟凑够两拍；跳拍后重新积累。`max-hold` 是最长连续静止拍数，不是耗时。盲行即使后来抵达，越过关闭的挡板仍然计为接触。

**分工：** StepHarbor 的 `workflow.Flow` 和 `Plan.Run(WithMaxSteps(2))` 串起“仿真→重放核验”。示例不另造调度器，也不逐拍做模型请求或写数据库。直接执行不会自动跨进程恢复；同种子启动新进程可以重现同一组实验。局部控制器只读当前观测，仿真世界独立判定有没有接触、异常时有没有移动。结束后只输出计数和动作/位置摘要前缀；重放比较完整摘要与全部统计。摘要相同可表示运动轨迹相同，不表示场景相同。验收失败返回非零状态。

**边界：** 60 个种子覆盖这里的 5 种挡板位置×4 种开启时间×3 种异常偏移；每种都跑三个本应到站和一个本应停住的场景。每次最多 40 个逻辑拍，无连续运动、惯性、硬件通信，不检测“数值看似合法但内容虚假”的观测。两个负对照不是竞品。微基准只测 Go 策略函数，不是实际延迟、真实机器人安全验证，也不是对 ROS 性能的比较。

设计参考：[Nav2 Collision Monitor](https://docs.nav2.org/jazzy/configuration_and_development/configuration_guide/core_servers/collision_monitor/configuring_collision_monitor_node/) 的观测超时和停车优先级、[ROS 2 生命周期](https://design.ros2.org/articles/node_lifecycle.html) 的显式激活边界，以及[阿里云 AI Agent Handbook](https://github.com/aliyun/ai-agent-handbook) 的评估和运行视角。只借鉴设计，不引入上游代码或运行时。

运行 `python3 scripts/generate-example-architecture.py --example robot-system1` 生成架构报告。[在线架构预览（main 部署后可见）](https://liangyt123.github.io/stepharbor/architecture-robot-system1.html)。
