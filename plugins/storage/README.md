# Storage adapters

Storage plugins implement core queue, DAG and orchestration contracts. The application facade assembles the adapter; core packages do not import storage plugins.

`memory` provides process-local transactional storage using go-memdb. Data does not survive process exit. Queue, graph and join records share one transaction domain.

`dagsql` implements the durable DAG contract over the GORM queue transaction for SQLite, PostgreSQL and MySQL.

For a memory-only application, import `plugins/storage/memory` directly and use
`stepharbor.Config{Storage: memory.Storage(), RecordCodec: record.RecordOptions{}}`
(with `plugins/codec/record`). This avoids the combined application and preset
packages, which still reference other backends. The independent fixture in
`testdata/downstream-memory` is checked with CGO disabled, including its actual
package dependency closure and two fresh scoped runs.
