# Performance investigation

Use this reference with the [iteration guide](iteration.md) for changes to
latency, throughput, resource use and scalability, including comparisons with
other runtimes. Pick the signal that matches the workload, such as response
time, overload behavior, recovery time or the amount of state an operation
touches.

## Find the cost and its owner

1. Reproduce the workload through its normal entry point. Record the revision,
   topology or request mix, resource limits, backend and persistence settings.
   Make the timing boundary explicit, including admission and result reads when
   they are part of the reported latency.
2. Pair an outcome with a mechanism counter. For DAGs, count physical jobs,
   claims, commits or storage calls per logical graph. Separate queue and
   permit wait from handler time and storage service time when evidence points
   there. Use CPU, allocation, mutex or block profiles as needed. Record
   cumulative allocation separately from peak RSS and cumulative goroutine
   wait separately from wall time.
3. Follow the hot operation to its caller and authoritative state owner.
   Inventory what the benchmark can actually vary. Check plan eligibility,
   configuration and the observed runtime path. Fixed plan types or a missing
   execution mode can exclude an architecture from an entire search.

## Make the bottleneck a variable

Write a candidate in terms of the observation, the mechanism to change, the
counter expected to move, the matched control and the behavior to verify.
Consider the structural boundary implicated by the evidence as well as settings
within it. Trace costs across these boundaries and select the layers that
explain the observed behavior.

| Boundary | Mechanisms to investigate | Signals to compare |
| --- | --- | --- |
| Request admission and observation | Backpressure, dispatch windows, targeted notifications and polling | Arrival rate, outstanding work, overload behavior and time from terminal commit to API return |
| Worker and resource scheduling | Shared or partitioned pools, local queues, stealing, fairness and permit lifetimes | Queue and permit wait, idle capacity, contention and tail latency across routes |
| Workflow, search and DAG | Execution granularity, fusion, dependency tracking and ready node indexes | Physical work per logical operation, critical path and fan-in coordination |
| Storage and recovery | Write coalescing, index layout, state ownership, leases and checkpoint cadence | Store round trips, write amplification, duplicate work and recovery time |
| Data layout and encoding | Compact records, suitable maps or bitmaps, immutable pages and buffer ownership | Allocation per operation, copied bytes, cache locality and peak memory |
| Go runtime and system | Goroutine lifetime, GC, timers, synchronization and network or disk waits | Runnable delay, timer wakeups, GC work and blocking time from profiles or traces |
| Multiple processes and nodes | Partition ownership, balancing, leasing and data locality | Network traffic, per-partition skew and failover under the same resource budget |

Turn a signal into a controlled experiment. Common cases include the following.

| Observation | Candidate to test | Control or mechanism check |
| --- | --- | --- |
| Each tiny node pays for a claim and a commit | Compare node leases with a batch or graph lease for eligible work | Keep topology, code and input fixed. Verify which route ran and count claims and commits per graph. |
| Several dependent calculations share the same partition | Fuse or chunk work inside the partition | Keep logical output fixed. Measure physical jobs and check intermediate results and retry scope. |
| Completion writes contend, yet batches fill slowly | Batch queued completions and dispatch immediately under sparse load | Test sparse and saturated workloads with matching resources. Compare flush wait, batch size, latency and allocation. |
| Completion latency persists after storage gets faster | Split submission, execution, final commit and observation timing | Compare the same workload and results as seen through the public API. |

When another project suggests a candidate, inspect the mechanism in its pinned
documentation or source. Spark suggests partition-local processing, Ray local
admission and placement, Temporal recovery from event history, River queue
notification and completion batching, and LangGraph checkpoint boundaries.
Go runtime traces can test whether a suspected scheduling or GC cost is present.
Map each borrowed mechanism to an operation count and a StepHarbor experiment.
Account for differences in delivery, durability, retries and visible state
before interpreting a cross-framework result.

## Compare performance

Use the same fixture and resource budget for each candidate. Alternate baseline
and candidate order across repeated samples. Compare paired latency or
throughput, tail latency with enough samples, and the mechanism counter.
Repeat at a representative topology or load level when selecting a design
based on a particular workload.

Keep raw samples with the results. Use the hot operation that remains, or a
counter that failed to move, to propose the next candidate. A search can rank
only the modes it executes. Keep timing trials isolated when candidate
generation is parallel.

The [DAG recipe optimizer](../../../../benchmarks/optimizer/README.md) searches
Worker and admission limits, chunking and fusion. Its fixture uses
`workflow.Transform`. To test graph-level execution, use the same sealed,
replay-safe compute fixture against a revision or configuration that keeps
per-node scheduling and one that admits a graph lease. Keep topology fusion
as its own variable. The [Memory benchmark](../../../../benchmarks/results/memory-batches.md)
and [Redis benchmark](../../../../benchmarks/results/redis-leases.md) illustrate
paired lease comparisons and scope controls. Resolve repository paths against
the pinned framework checkout when using an installed copy of this Skill.

The [Memory FanOut study](../../../../benchmarks/results/memory-join-leases.md)
shows the same iteration outside DAG execution. It compares queue granularity,
group width, concurrent producers and checkpoint memory layout separately.
