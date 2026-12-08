# Recovery HTTP adapter

Import plugins/recovery/http (package recoveryhttp) to expose the failed-job
listing and replay endpoints. Authorization remains mandatory. Retry decisions,
attempt limits, permanent error semantics and the recovery manager stay in
src/recovery. No changes to queue persistence or replay semantics.
