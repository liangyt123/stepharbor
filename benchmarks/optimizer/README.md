# DAG recipe optimizer

Run a local search through StepHarbor's `BindSearch`. Each evaluation starts an isolated Memory-backed `BindDAG` application with the same CPU, database and live-job quotas.

```sh
GOMAXPROCS=4 go run -buildvcs=false ./benchmarks/optimizer > optimizer-report.json
```

The report contains the baseline, elapsed time, candidate receipts, four team selections and the recipe accepted for this workload. Trials run one at a time so competing candidates cannot distort each other's timing. Each stage evaluates the actual typed DAG, including admission, Worker execution, checkpoints and result loading. Every measured run checks the entire ordered output.

1. Four teams explore Worker count, DAG admission concurrency, chunk size and stage policy. There are up to three proposals per team plus a shared baseline.
2. Each team contributes its best screen result. The search evaluates combinations of two or more team selections against the same fixtures.
3. The best single-axis proposal and up to two combinations advance to new fixtures. The search alternates execution order against the baseline and keeps a same-budget combination in the shortlist when available. A smaller resource budget wins when its score is within 5% of the fastest qualifying candidate.
4. The selected recipe executes another independent fixture pair. It must win at least 75% of samples, improve paired median time by at least 5%, keep each fixture's P95 at or below baseline, preserve the exact output and pass injected retry and in-flight cancellation checks. The report returns the baseline when acceptance fails.

The default search evaluates at most 28 recipes over four rounds. The program applies a promoted recipe only inside the local acceptance workload. Chunking and fusion assume pure computations and change the unit of retry. Results describe these fixtures and the available machine resources. The shared board is stored in the Memory search checkpoint and exported in the JSON report.

## Supply model proposals

A planner or model can submit a complete proposal array with `-proposals file.json`. Each team may change only its own axis, and the program validates the whole file before executing work. The built-in proposals use deterministic rules. The command accepts typed recipes and executes the fixed workload.

```json
[
  {
    "team": "chunk",
    "recipe": {"workers": 4, "parallel": 4, "chunk": 8, "fuse": false, "heavy_first": false}
  },
  {
    "team": "stage",
    "recipe": {"workers": 4, "parallel": 4, "chunk": 1, "fuse": true, "heavy_first": false}
  }
]
```

Teams are `workers`, `admission`, `chunk` and `stage`. The baseline uses four Workers, four graph permits, one item per chunk, and both stage switches off. Integer settings are bounded to 1–16. Each team may submit up to three distinct proposals.

## Expand an accepted recipe

```sh
GOMAXPROCS=4 go run -buildvcs=false ./benchmarks/optimizer -expand optimizer-report.json > optimizer-expansion.json
```

Expansion verifies the report contains a completed acceptance receipt for the selected recipe. It pairs that recipe with the original baseline on a skewed 320-item graph and batches of eight concurrent 96-item graphs. Each wave starts all its graphs together. The report includes wave makespan and per-graph P95 from that common start. A recipe is applied to these pure workloads after both scopes pass the latency gates and retry and cancellation checks pass again.

The transaction-domain trials then keep the recipe and the total Worker, CPU, database and live-job budgets fixed. They compare one Store with two independent Stores. Each wave mixes four 96-item graphs with four 320-item skewed graphs. The comparison covers even placement, putting the four heavier graphs in one domain, and a tenant whose eight graphs are pinned to one domain. Each Store has its own application resource coordinator. Rebalancing and cross-domain scheduling are outside this comparison. When graph sizes differ, `jobs_per_graph` is the minimum and `max_jobs_per_graph` is the maximum. Placement trials provide evidence for a deployment decision.

### Which layer owns each change

| Evidence | Boundary |
| --- | --- |
| Worker count and graph admission limits | Application configuration within the existing Worker, Scheduler and graph-store contracts. |
| Fusion and chunking | Application DAG topology, persisted job identities and retry units. The pure-workload comparison checks every final item, and the checkpoint trial separately checks original intermediate IDs and values. The program retains the original checkpoint layout when those receipts are required. |
| Independent Stores | Transaction ownership and placement. The experiment places whole graphs in a Store and verifies that append succeeds in that Store while the same run is absent from the other Store. An application adopting this layout needs stable routing for create, append, reads, retries and cancellation. |
| One graph spanning domains | A separate coordination design with explicit commit, dependency delivery, idempotency and recovery guarantees. These measurements cover one owner per graph. |

A topology with already published checkpoint IDs should use a versioned rollout. Width 320 keeps the original graph at 961 physical nodes, within the existing 1,000-node limit. A separate 2,048-item probe checks whether the original shape is rejected without leaving a run, then verifies every output of the rewritten shape if it fits the same limit. All expansion measurements in this command use local Memory Stores.
