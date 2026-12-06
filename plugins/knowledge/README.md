# Typed knowledge catalog

Optional local SQLite catalog. Records are scoped by catalog, environment
(scope), exact group and stable ID. Typed JSON values are bounded, inserts
are idempotent (first write wins), and bounded lookup orders by priority
then ID. View and Update provide transaction boundaries.

Applications choose the record types, scope, groups, relevance scores and
validation rules. Stored data is advisory, not a verified claim. This
plugin does not own workflow checkpoints, jobs, embeddings or scheduling.
It creates separate knowledge tables in the caller's database, and uses
the existing SQLite dependency. It is not a vector database. Transaction callbacks must avoid external effects and reentrant calls.
