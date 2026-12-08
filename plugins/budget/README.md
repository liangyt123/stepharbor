# Budget adapters

Core src/budget owns the Store contract and reference transition rules.
SQL (SQLite/PostgreSQL/MySQL) and Redis adapters are optional. Import
plugins/budget/sql or plugins/budget/redis and construct the backend explicitly.
Existing database tables, receipt format and Redis keys are unchanged.
The shared contract tests cover atomic reservations, idempotency and races.
