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
GC, cloud adapter, arbitrary code execution, GPU/Slurm backend,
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

## Bounded local container execution (experimental)

NewDocker selects an absolute Docker CLI path, a local daemon endpoint, a
prebuilt immutable local image ID (sha256), and a fixed operator-owned Linux
container entrypoint. On Unix use `/var/run/docker.sock` (the original path
form) or `unix:///var/run/docker.sock`. On Windows use a local named pipe,
for example `npipe:////./pipe/dockerDesktopLinuxEngine` or
`npipe:////./pipe/docker_engine`. TCP, SSH, remote named pipes and implicit
Docker contexts are rejected. The entrypoint is a Linux container path (such
as `/bin/sh`), not a Windows host path. Named-pipe reachability and required
Linux isolation support are checked by Run before container creation.
Run accepts bounded stdin; it creates no durable execution record and is
only for short repeatable operations. It checks Linux resource support and
builtin seccomp, rejects image-declared volumes, and requires no network,
read-only root, 16 MiB temporary filesystem, non-root UID, dropped caps,
no-new-privileges, 256 MiB memory/swap cap, one CPU and 64 PIDs. No host
mounts, Docker socket, inherited credentials, model-selected flags or pulls.
Cancellation uses a separately bounded container removal request; ambiguous
creation/cleanup is reported with container identity. A host crash or daemon
outage can leave a container; operators must reconcile labeled containers.
Trusted daemon, image (including its environment) and dependency review are
required. Shared kernel isolation is not a proof of arbitrary-code safety.
Long or mutable jobs still require the durable Executor contract.
See the actual [DeepSeek integration](../harness/deepseek/INTEGRATION.md).

The generic isolation probe is independent of Harness and upstream plugins:

```sh
bash plugins/executor/run-sandbox-smoke.sh
```

On Windows with Docker Desktop in Linux-container mode, run the same probe
from the repository root in PowerShell. This requires a trusted local daemon
with all of the existing isolation features enabled:

```powershell
$env:STEPHARBOR_SANDBOX_ENDPOINT = 'npipe:////./pipe/dockerDesktopLinuxEngine'
$iid = Join-Path $env:TEMP ('stepharbor-image-' + [guid]::NewGuid())
docker --host $env:STEPHARBOR_SANDBOX_ENDPOINT build --iidfile $iid -f plugins/executor/testdata/Dockerfile plugins/executor/testdata
if ($LASTEXITCODE -ne 0) { throw 'Docker build failed' }
$env:STEPHARBOR_SANDBOX_IMAGE = (Get-Content $iid -Raw).Trim()
Remove-Item $iid
go test -count=1 -timeout=3m -v -run '^TestDockerIsolation
DeepSeek owns its separate integration fixture and test.

NewDockerWithLimits accepts an operator-selected bounded resource profile
(memory 64–16384 MiB, CPUs 1–8, PIDs 16–512, tmpfs 1–256 MiB, positive
timeout up to five minutes). NewDocker retains its original defaults.
Isolation policy is invariant; model-controlled Docker flags remain forbidden.
Native Lean uses the same runner for independent candidate and replay
containers. DockerExitError carries bounded start/attach diagnostics; its
exit code alone does not establish container or mathematical result status.
 ./plugins/executor
```

The Windows host still runs Linux containers; native Windows containers are
not supported. The probe uses only the minimal runtime image in `testdata/Dockerfile`.
DeepSeek owns its separate integration fixture and test.

NewDockerWithLimits accepts an operator-selected bounded resource profile
(memory 64–16384 MiB, CPUs 1–8, PIDs 16–512, tmpfs 1–256 MiB, positive
timeout up to five minutes). NewDocker retains its original defaults.
Isolation policy is invariant; model-controlled Docker flags remain forbidden.
Native Lean uses the same runner for independent candidate and replay
containers. DockerExitError carries bounded start/attach diagnostics; its
exit code alone does not establish container or mathematical result status.
