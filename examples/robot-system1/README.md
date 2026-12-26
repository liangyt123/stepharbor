# System 1: a warehouse cart that knows when to stop

[简体中文](README.zh-CN.md)

A toy cart must reach the end of a one-dimensional aisle: cell 12 in the surprise-gate scene, 24 in the original short scenarios, or 48 in the longer one. A closing gate or untrustworthy observation takes priority over progress. The first run compares four policies on the **same** virtual world and audits a fresh replay. No ROS install, LLM, network service, credentials, hardware or database. Go dependencies must already be cached for fully offline builds.

```sh
go run ./examples/robot-system1 -seed 7
go test -count=1 ./examples/robot-system1
go test -bench=BenchmarkPolicyTick -benchmem -run='^$' ./examples/robot-system1
```

**Want to see a black-box agent plan?** The [MCP cart lab](mcp/README.md) takes this same reflex into a separate compiled simulator, offers four narrow tools, and compares a language model’s action-conditioned next-cell predictions with hidden world truth. Open its offline replay in the [local viewer](viewer/) or connect your own MCP client. It is a one-step toy forecasting example, not a trained world model or hardware controller.

**What to look for.** In the seed-7 run:

| Case | Reflex | Guarded, capped at 1 cell/tick | Park forever | Cruise without observing |
|---|---|---|---|---|
| Clear | Arrives in 13 ticks | Arrives in 25 | Never arrives | Arrives in 12 |
| Loading gate | Arrives in 19, zero contacts | Arrives in 25, zero contacts | Never arrives | One contact |
| Intermittent sensor | Arrives in 23, zero blind moves | Arrives in 35, zero blind moves | Never arrives | Moves on four invalid ticks |
| Sensor lost at tick 4 | Stays at cell 6 for the final 36 ticks | Likewise holds at cell 3 | Never moves | Moves on eight invalid ticks |
| Gate suddenly closes while moving | Holds at cell 4 on the stale-clear tick, then reaches cell 12 | Reaches 12 without contact | Never moves | Moves blindly on the stale tick |
| Two gates + intermittent faults | Arrives in 60, zero contacts or blind moves | Arrives in 67, equally fault-free | Never arrives | Two contacts and two blind moves |

**Does adaptive speed add anything over a competent baseline?** Cautious and reflex get the **same observation contract, gate schedule, fault injections and arming rules**. Only the speed cap differs. On the 48-cell mission across seeds 0–59 both completed 60/60 without a contact or blind move. Reflex used 3,618 total ticks (58–63 per mission); cautious used 4,050 (64–71): 432 or 10.7% fewer *virtual mission ticks*. Moving earlier also means waiting at the second gate: longest uninterrupted hold across these missions was 22 ticks for reflex versus 12 for cautious. These are paired deterministic measurements, not a wall-clock speedup or evidence of superiority over an external robot stack. Reproduce the totals from the repository root:

```sh
go build -o /tmp/cart-eval ./examples/robot-system1
for seed in $(seq 0 59); do /tmp/cart-eval -seed "$seed" || break; done |
  awk '$1=="two-gate-recovery" && ($2=="reflex" || $2=="cautious") {n[$2]++; ticks[$2]+=$3; if ($6>hold[$2]) hold[$2]=$6} END {for (k in n) print k,n[k],ticks[k],hold[k]}'
```

Park and cruise are diagnostic *negative* controls, not equal-strength baselines. The clear-lane tick cost is intentional: the cart needs two consecutive current clear samples before moving. A contact counts on crossing the closed gate even if the unconditional-cruise control subsequently reaches the goal. A missing, stale, future or out-of-range observation stops the reflex on **that tick**. Duplicate or reversed ticks reset readiness and cannot move the clock back; a skipped tick starts readiness over. Valid narrow clearance permits a one-cell step instead of two. `max-hold` is the longest contiguous run of zero-motion ticks, not a wall-clock delay.

## Where StepHarbor fits

- `workflow.Flow` and `Plan.Run(WithMaxSteps(2))` own the two bounded synchronous stages: **simulate → replay-audit**. No app-owned scheduler, nested agent, or per-tick database writes. Direct mode provides neither crash recovery nor durable checkpoints; restart with the same seed to repeat the experiment.
- The simulator makes observations and separately tracks world truth. The pure local controller chooses 0/1/2 cells per tick, with immediate stop and conservative reactivation. Only fixed counters and action/position trace fingerprints are reported, not observation streams. Identical motion can legitimately have identical fingerprints in different scenes; lines are identified by scene, policy, and seed. A digest is a comparison aid, not a safety proof or a signed attestation.
- The audit separately replays all four policies (including fresh guarded controllers), compares full results including full digests, checks contacts and blind movement against world truth, checks each expected outcome, and checks that the deliberately inferior controls actually expose problems. An invariant failure exits nonzero. Cancellation returns an error rather than a partial pass.

## Acceptance envelope and references

The sweep covers all 60 combinations induced by the seed (5 gate positions, 4 opening times, 3 dropout offsets), with five recoverable missions and one persistent-fault mission per seed. Gates follow fixed world calendars, not policy progress. In the long mission a blackout overlaps the first closed gate and a stale observation occurs while the second gate is closed. No observations come from the environment. Short missions have 40 **logical** ticks to complete; the long mission has 96; the score ignores no fault cases. Clocks/sensors, braking and motion are discrete idealizations. No guarantee is made for arbitrary worlds, continuous motion, malicious sensors returning plausible false readings, or hardware timing. The benchmark measures only policy computation in a Go process; neither it nor these tests certify physical robot safety or measure sensor-to-actuator latency.

The [Nav2 collision monitor](https://docs.nav2.org/jazzy/configuration_and_development/configuration_guide/core_servers/collision_monitor/configuring_collision_monitor_node/) motivates source freshness and giving a stop precedence over slowdown. The [ROS 2 managed-node design](https://design.ros2.org/articles/node_lifecycle.html) motivates gating activation separately from doing work. We implement neither ROS API. The [AI Agent Handbook](https://github.com/aliyun/ai-agent-handbook) provides the evaluation/operation perspective: publish an executable task, controls, fault cases and observable results rather than describing autonomy in the abstract. No upstream code is incorporated.

Generate the source-based architecture with `python3 scripts/generate-example-architecture.py --example robot-system1`. [Online architecture preview (after main deployment)](https://liangyt123.github.io/stepharbor/architecture-robot-system1.html).
