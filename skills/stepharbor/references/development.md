# Development reference

See the repository root README, GUIDE, ARCHITECTURE, docs/APPLICATION and src/dag/README. Inspect actual code and version instead of inventing API names.

A DAG node receives dag.Task[Q,R] with ID, GraphID, Input and ordered Parents. BindDAG(app,name,version,limits,child) returns GraphHandle. Submit/Run seal the graph; Create/Append/Seal support bounded expansion. Snapshot observes metadata; Await observes terminal results without driving scheduling. Cancel fences admitted nodes. SQL-only SubmitSQL enlists domain writes in the graph admission transaction. Redis rejects SQL callbacks. SQL outbox, arbitrary edge changes and graph retention are not supported.

Use examples/automated-testing, examples/deep-research and examples/scientific-discovery as starting points. The last combines Search with explicitly submitted DAG verification. Do not infer production performance from synthetic examples.
