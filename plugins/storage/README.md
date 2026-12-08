# Storage adapters

Storage plugins implement core queue, DAG and orchestration contracts. The application facade assembles the adapter; core packages do not import storage plugins.

`memory` provides process-local transactional storage using go-memdb. Data does not survive process exit. Queue, graph and join records share one transaction domain.

`dagsql` implements the durable DAG contract over the GORM queue transaction for SQLite, PostgreSQL and MySQL.
