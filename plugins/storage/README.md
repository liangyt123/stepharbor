# Storage adapters

Storage plugins implement core queue, DAG and orchestration contracts. The application facade assembles the adapter; core packages do not import storage plugins.

For an independent application, choose exactly one storage factory and the record codec explicitly with stepharbor.Config. All paths below are relative to plugins/storage:

| Backend | Factory | Connection ownership |
| --- | --- | --- |
| Memory | memory.Storage() | Private process-local transaction domain, lost on close or restart |
| SQLite | sqlite.Storage(path) | Application owns file connection; pure Go, no CGO or system SQLite required |
| SQL | orchestration.Storage(gormqueue.Store, prefix) | Caller owns GORM connection and selects dialect driver |
| Redis | redisqueue.Storage(redisqueue.Store) | Caller owns standalone Redis client; dedicated prefix, persistence and noeviction |

Memory workers receive local ready hints by claim kind and version. The hints follow transaction commits and support wildcard workflow kinds. Workers still poll for scheduled tasks and expired leases. Memory DAG waiters are notified when a transaction commits a sealed graph with all nodes terminal.

Memory DAGs keep immutable declaration positions and parent lists and store node state in ordered pages. Each page tracks ready nodes in a bitmap, and the ready index only includes pages with ready nodes. Admission visits pages and their ready nodes in declaration order. A write transaction copies each touched page at most once. The reverse dependency index points directly to downstream node positions. Workers can group effect-free completions according to the existing persistence policy and coalesce dependency updates for children that are still waiting. Result writes and graph accounting share the fenced transaction. DAGs keep a compact copy of each staged input until admission. DAG consumers read results in bounded snapshots and decode owned bytes in caller order.

Use record.RecordOptions{} from plugins/codec/record for BindTask. For PostgreSQL or MySQL, import only the appropriate GORM dialect. SQL and Redis share internal join traversal and recovery logic without sharing persistence implementations. The Redis JoinStore lives in plugins/storage/redis; SQL join and DAG continue to use the same GORM transaction. SQLite preserves its owned single-connection shutdown semantics.

The combined application and preset packages intentionally import all backend factories; even preset.New imports those packages. Avoid them when dependency isolation matters. Go module downloads may still include unrelated requirements; the actual compiled package closure is checked with independent consumer fixtures in CI. Full backend recovery semantics require real integration tests.
