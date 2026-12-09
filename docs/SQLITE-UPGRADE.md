# SQLite cross-version upgrade contract

The Persistence upgrade workflow builds the same independent consumer twice:
the baseline module is resolved from the exact PR base commit (no local
replacement) with CGO enabled; the candidate is built from the checked-out
PR merge tree with CGO disabled. The baseline process writes a completed
task and a workflow awaiting an external event, then closes the database.
The candidate process must retrieve the completed result without executing
its callback again, deliver the pending approval using the original key,
and submit and finish a new task.

Use the workflow's manual dispatch with a full supported baseline commit
SHA to repeat this check before a release. The baseline must be an ancestor
of the candidate. This test uses disposable SQLite state, not production
data. It covers a sequential forward upgrade, not mixed-version deployment,
downgrade, all storage formats, every task type, or crash during migration.
Back up durable state and validate application-specific workloads before
upgrading; restoring Go module files does not roll back database migrations.

The candidate owns the fixture and workflow; code-owner review and branch
protection remain necessary to prevent weakening these checks. Expand the
contract when a supported persistence format or workflow behavior changes.
