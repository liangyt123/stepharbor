# Application storage assembly

Explicit built-in factories SQLite, Memory, SQL and Redis return
stepharbor.Storage via CustomStorage. The facade imports no backend.
The factories preserve ownership, lazy graph initialization and connection
cleanup semantics. Set Config.RecordCodec for BindTask, for example
record.RecordOptions{}. Other bound plans use their own codec.
