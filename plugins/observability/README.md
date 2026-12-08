# Observability adapters

Prometheus text exposition and duration histograms: import
plugins/observability/prometheus. Go runtime profiles: import
plugins/observability/pprof (package runtimeprofile). Configure the profiling
listener explicitly and restrict access. Runtime observations and provider-neutral
tracing remain in core. Existing metric names and profiling routes are unchanged.
