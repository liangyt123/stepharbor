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

Memory DAG nodes store their status and bounded remaining-dependency count in compact fields and expose them through snapshots. A separate adjacency page holds the dependents of each parent position. An append publishes immutable chunks in the graph transaction so older readers retain their original view and completion can visit children in declaration order.

Memory DAGs keep immutable declaration positions and parent references and store node state in ordered pages. Each page tracks ready nodes in a bitmap, and the ready index only includes pages with ready nodes. Admission visits pages and their ready nodes in declaration order. A write transaction copies each touched page at most once. The reverse dependency index groups edges by graph and parent position, then orders them by child position. Workers can group effect-free completions according to the existing persistence policy, coalesce dependency updates for children that are still waiting, and write the final counters once per affected graph. The fenced completion transaction publishes the canonical queue record and a reference to it in the node page. Parent hydration, full graph results and partial graph results follow page positions to read the canonical records. DAG admission copies each staged input into store ownership. The queue reuses those bytes when the node becomes ready and gives each claim its own payload copy. Result reads use bounded snapshots and pass owned bytes to decoders in caller order.

Use record.RecordOptions{} from plugins/codec/record for BindTask. For PostgreSQL or MySQL, import only the appropriate GORM dialect. SQL and Redis share internal join traversal and recovery logic without sharing persistence implementations. The Redis JoinStore lives in plugins/storage/redis; SQL join and DAG continue to use the same GORM transaction. SQLite preserves its owned single-connection shutdown semantics.

The combined application and preset packages intentionally import all backend factories; even preset.New imports those packages. Avoid them when dependency isolation matters. Go module downloads may still include unrelated requirements; the actual compiled package closure is checked with independent consumer fixtures in CI. Full backend recovery semantics require real integration tests.
