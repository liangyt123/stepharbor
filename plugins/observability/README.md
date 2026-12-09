# Observability adapters

Prometheus text exposition and duration histograms: import
`plugins/observability/prometheus`. Go runtime profiles: import
`plugins/observability/pprof` (package runtimeprofile). Configure the profiling
listener explicitly and restrict access. Runtime observations and provider-neutral
tracing remain in core. Existing metric names and profiling routes are unchanged.

## Production quick path

The application owns the metrics endpoint, log policy, tracer provider,
sampling and exporter shutdown. No monitor or exporter is started implicitly.
Attach existing hooks before binding any plans:

```go
import (
    "net/http"

    "github.com/liangyt123/stepharbor"
    metrics "github.com/liangyt123/stepharbor/plugins/observability/prometheus"
    "github.com/liangyt123/stepharbor/src/worker"
)

func observe(cfg *stepharbor.Config, mux *http.ServeMux) {
    var attempts metrics.Duration
    var persistence metrics.Persistence
    previous := cfg.ConfigureWorker
    cfg.ConfigureWorker = func(info stepharbor.WorkerInfo, w *worker.Config) error {
        if previous != nil {
            if err := previous(info, w); err != nil { return err }
        }
        oldAttempt, oldPersistence := w.Observe, w.ObservePersistence
        attempt := metrics.ObserveWorker(&attempts)
        persist := metrics.ObservePersistence(&persistence)
        w.Observe = func(o worker.Observation) {
            attempt(o)
            if oldAttempt != nil { oldAttempt(o) }
        }
        w.ObservePersistence = func(o worker.PersistenceBatch) {
            persist(o)
            if oldPersistence != nil { oldPersistence(o) }
        }
        return nil
    }
    mux.HandleFunc("/metrics", func(w http.ResponseWriter, r *http.Request) {
        w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
        metrics.WriteDuration(w, "step", "all", &attempts)
        metrics.WritePersistence(w, "step", &persistence)
    })
}
```

Serve this mux only on a restricted administration listener with timeouts.
Use constant metric prefixes and bounded names; never include job IDs,
customer IDs, payloads or raw error strings as metric labels. Existing
observation callbacks run inline: keep them fast, concurrency-safe and
non-panicking; avoid synchronous network export. If using a buffered
exporter, bound its queue, track dropped telemetry and close it after workers.
Use application-owned structured logging or Config.OnError for error details
after redaction; do not log secrets or full business payloads. Enable pprof
only when needed, on a separate protected listener. It changes process-wide
profiling settings; use a single owner and call its cleanup.

## What the metrics mean

| Signal | Contract |
| --- | --- |
| middleware.Observe | Handler attempt, may repeat |
| worker.Config.Observe / ObserveWorker | Observed handler/validation duration and error, not terminal success |
| ObservePersistence | Observed direct/batched persistence timing, not an acknowledgement of successful durable commit |
| WriteBatch | Processor counters and aggregate timings |
| WriteDB / WriteResources / WriteLane | Connection, admission and resource pressure |
| Handle.Status / GraphHandle.Snapshot | Durable task/graph observation, not a process-wide aggregate |
| tracing.Tracer | Worker and operation span hook; worker span currently ends before persistence |

Persistence metrics add four fixed combinations of mode (apply/advance)
and path (batch/direct). The counters track observed batches, items,
capacity, duration in seconds, and sums of reported per-batch mean item
queue waits. Scrapes are approximate during concurrent updates.

Example PromQL for Grafana (prefix step):

- Observed persistence items/s: `sum(rate(step_persistence_observed_items_total[5m]))`
- Batch fill ratio: `sum(rate(step_persistence_observed_items_total{path="batch"}[5m])) / sum(rate(step_persistence_observed_capacity_total{path="batch"}[5m]))`
- Mean observed batch duration: `sum(rate(step_persistence_duration_seconds_total[5m])) / sum(rate(step_persistence_observed_batches_total[5m]))`
- Mean of reported batch item waits: `sum(rate(step_persistence_queue_wait_mean_seconds_total[5m])) / sum(rate(step_persistence_observed_batches_total[5m]))`

Handle zero denominators as no observations, not zero latency. The latter
queue-wait measure weights each observation equally, not each item. Do not
use these counters as business success rate, durable commit rate, or complete
retry/lease-loss metrics. Queue age/backlog, persisted terminal outcomes,
retries and lease loss still need authoritative store/runtime coverage;
do not approximate them by counting handler invocations.

## Distributed traces

Import `plugins/observability/otel` to adapt a caller-owned OpenTelemetry
tracer and W3C Trace Context propagator. No provider, global setting, SDK,
collector or exporter is installed by the adapter. For a caller-configured
`trace.TracerProvider` named provider, compose the worker policy:

```go
import (
    "github.com/liangyt123/stepharbor"
    adapter "github.com/liangyt123/stepharbor/plugins/observability/otel"
    "github.com/liangyt123/stepharbor/src/worker"
    "go.opentelemetry.io/otel/trace"
)

func configureTracing(cfg *stepharbor.Config, provider trace.TracerProvider) {
    if provider == nil { return }
    tracer := adapter.NewTracer(provider.Tracer("stepharbor"))
    previous := cfg.ConfigureWorker
    cfg.ConfigureWorker = func(info stepharbor.WorkerInfo, w *worker.Config) error {
        if previous != nil {
            if err := previous(info, w); err != nil { return err }
        }
        w.Tracer = tracer
        w.Propagator = adapter.Propagator{}
        return nil
    }
}
```

Use the same tracer in `operation.Config.Tracer` for standalone operations.
For persisted parent context, set `workflow.Spec.Propagator` to
`adapter.Propagator{}` when building the plan, so job creation injects
the W3C carrier. Worker extraction alone does not inject context at
submission. Flow/BindTask do not directly expose this option; complete
cross-process propagation for those entry points is not yet guaranteed.
Worker spans end before persistence and do not certify durable success.
The adapter sets only a generic error status (no raw error bodies or
baggage). Trace names and tracestate remain application-controlled data;
use bounded, non-sensitive names and appropriate trust/sampling policies.

Configure a bounded asynchronous SDK/exporter in the application if needed.
Shutdown the provider after application workers stop. Provider callbacks
are invoked inline and must not block or panic. The adapter adds OTel API
modules to the root Go module graph, not to the compile dependency closure
of applications that do not import this plugin. It uses OTel v1.44.0
to retain the Go 1.25 baseline; later releases requiring Go 1.26 are
outside this baseline. The adapter does not require the SDK or an exporter.
Verify the application's dependency closure with go list -deps and run
the actual backend and trace exporter integration in your deployment.

## Verification

Run `go test -race ./plugins/observability/...` and
`go test -run '^$' -bench BenchmarkObservePersistence -benchmem ./plugins/observability/prometheus`.
Benchmark the complete application with monitoring off/on before making
production throughput or memory claims; the recorder microbenchmark is not
an end-to-end performance measurement.
