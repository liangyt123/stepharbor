# Executor and artifact boundaries

[简体中文](README.zh-CN.md)

An Executor submits, inspects and requests cancellation of a service-defined
operation. The HTTP adapter uses PUT /executions/{id} (JSON Spec),
GET /executions/{id}, and DELETE /executions/{id}, returning JSON Status.
An identical submission must return the original execution; a conflicting
spec must return HTTP 409. Unknown IDs return 404. The service is responsible
for durable idempotency, deadline enforcement, authorization, resource
isolation and a real cancellation protocol. Persist the ID, exact spec
and absolute deadline in a workflow checkpoint before submission.
Use a stable key across retries. Long jobs should wait via durable callback
or timer-based inspection, not hold a Worker for their entire lifetime.

Artifact references carry SHA-256, length and media type. Filesystem.Put
streams into a bounded temporary file, fsyncs, atomically links the digest
and fsyncs the directory. Open verifies size and digest before returning a
reader. The directory must be private/trusted, and local storage is not
shared across nodes unless a suitable filesystem is provided. No automatic
GC, cloud adapter, arbitrary code execution, container/GPU/Slurm backend,
or guaranteed external cancellation is included. Content created before a
failed workflow commit can remain orphaned; application retention must
account for durable references. A context cannot interrupt a Reader that
blocks inside its own Read implementation.

The scientific executor scenario exercises the actual HTTP client and a
SQLite-backed demo service using a fixed pure objective and content-addressed
reports. The service has no production authentication or sandbox; it is a
loopback test fixture. Its synchronous submission is a deliberate test
simplification, not a long-running executor implementation.

## Reconciliation primitives

SubmitConfirmed, InspectConfirmed and CancelConfirmed perform exactly one explicit remote action, validate request identity and validate the returned status. They do not retry, poll, settle budget, infer success from callbacks, or convert a missing record into a new submission. Use InspectConfirmed after a callback, lost response or restart when the durable identity is known. If a caller explicitly chooses to replay a submission, SubmitConfirmed uses the original persisted Spec and the remote service must enforce idempotency. A nonterminal or missing result is not proof of completion or cancellation. Domain workflows own deadline, wait/resume, retry, artifact verification and settlement decisions. The three example workflows use the shared primitives; no independent orchestration engine or background reconciliation loop is introduced.
