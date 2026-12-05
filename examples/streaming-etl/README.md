# Streaming ETL

Bounded source windows feed a durable workflow using an Operation with
typed batching and an estimated-memory admission budget. It processes
low/high/recovery bursts without restarting the worker, checks every output
and exact aggregate, and tests explicit nonblocking backpressure. No
external Kafka or warehouse is required. The source is synthetic; this
is a finite closed-loop load, not an indefinite paced stream or an RSS
benchmark. The durable queue results are the demonstration sink, not an
exactly-once external sink contract.
Run `go test -v ./examples/streaming-etl` or set
STEPHARBOR_SCENARIO_LOAD=1 for the larger burst.
