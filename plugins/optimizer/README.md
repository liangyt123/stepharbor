# Optimizer

Optional static Go policy plugin. Set `workflow.Spec.InlinePolicy` to `optimizer.Linear(0)` to preserve checkpoints on fork and join edges, or supply a lower positive inline limit. Core validates the proposal and retains the existing runtime guards. This is a conservative replay-scope tradeoff, not a guaranteed throughput improvement. Existing workflows do not change unless explicitly configured. Changing checkpoint policy requires a new deployed workflow version. See [extension guide](../../docs/EXTENSIONS.md).
