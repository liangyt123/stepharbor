# Automatic workload tuning

Real, sequential SQLite workflow bursts compare Auto, Latency and Throughput
profiles, then explore a higher concurrency for the observed winner.
The existing Search plan controls candidate budget and selects by measured
throughput using Rank. Each candidate has a disposable isolated queue.
The workload checks every result; no code is modified and no performance
threshold is asserted. Small CI samples, sequential result observation,
runner noise and queue prefill mean these are not production tuning advice.
No hard RSS or latency optimization is claimed. Run
`go test -v ./examples/auto-optimizer`.
