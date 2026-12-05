# Deep research

A root decomposes into two subquestions, each spawning two evidence leaves.
The recursive child workflow uses the same join-aware store as its leaf
jobs, with a single worker. Durable waits must release execution capacity
or the tree cannot finish. The root plan is recreated after the first spawn.
Tests check complete, ordered lineage on SQLite, PostgreSQL, MySQL and Redis.
Depth is explicitly bounded; recursive cancellation and shared budget
propagation are not claimed. No live model or web retrieval is used.
Run `go test -v ./examples/deep-research`.
