# Asynchronous model training

Four jobs submit idempotent requests to a deterministic simulator and
persist callback waits before any training finishes. A recreated plan
resumes from durable events, including duplicate callbacks. A local
weighted Resource budget admits two simulated 4 GiB jobs under an 8 GiB
limit, and releases permits after completion. Artifact references preserve
mock checkpoints; a single worker can resume every completion.

No GPU, real training, distributed GPU allocator, or durable external
execution ledger is implemented. The mock provider is in-memory, while
the workflow queue is durable. Production execution requires a real
idempotent provider and distributed resource/usage reconciliation.
Run `go test -v ./examples/model-training`.
