# Application storage assembly

Explicit built-in factories SQLite, Memory, SQL and Redis return
stepharbor.Storage via CustomStorage. The facade imports no backend.
The factories preserve ownership, lazy graph initialization and connection
cleanup semantics. Set Config.RecordCodec for BindTask, for example
record.RecordOptions{}. Other bound plans use their own codec.

Memory delegates to `plugins/storage/memory.Storage()`; use the direct factory
with stepharbor.Config when other backend dependencies must be excluded. The
combined application package itself still imports SQL and Redis adapters.
