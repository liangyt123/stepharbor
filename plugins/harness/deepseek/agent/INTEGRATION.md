# Complete DeepSeek Agent boundary (experimental)

This is the second integration direction. Use the official SDK and dsh
runtime rather than mount another copy of its Agent, Session or model
services inside the standalone tool Host. The direct runtime dependencies
are pinned separately to 0.2.3-alpha.4; installing them is optional and
does not enlarge the read-only tool host's package set.

## Direct SDK integration acceptance

```sh
bash plugins/harness/deepseek/agent/run-smoke.sh
```

The test launches real SDK processes with the upstream sdk-minimal
profile, a disposable home and workspace, an explicit loopback Messages
fixture, and local tool surfaces disabled. It checks a complete Agent
turn, persisted conversation across process replacement, that resume does
not enqueue the prior input again, that an explicit follow-up sees
the original history, and rejection of an unknown session. The provider
is synthetic; no model intelligence, production sandbox or arbitrary
tool safety is established. npm resolves transitive dependencies; they
are not locked. The normal Go build never installs Node.

The upstream SDK is already the direct client; there is no need to write
a competing client or a second Session store. For explicit interactive
use, see the pinned [official SDK guide](https://github.com/deepseek-ai/deepseek-harness/blob/dsh-v0.2.3-alpha.4/packages/sdk/client/README.md).
The minimal upstream profile normally grants full filesystem access;
use an independently isolated workspace and operator-owned profile.
Do not assume this test's disabled tool rows constitute a sandbox.

## Durable Executor integration is a separate contract

Use plugins/executor.Spec and plugins/executor/sqlledger for the external
operation identity, exact immutable submission, conflict detection,
fenced admission and terminal status. Use the existing artifact store
for the final answer; keep the authoritative Agent conversation in
the upstream Session store. A StepHarbor Workflow should submit and
reconcile by stable execution ID rather than drive each inner Agent turn.

The SDK allows a caller-chosen sessionId and returns a generated messageId
for each prompt. A session ID is NOT a prompt idempotency key. Resume
restores a persisted Session without sending new input and does not
replay historical events as new notifications. Reissuing a prompt after
a lost response may enqueue duplicate work. The pinned wire protocol
also has no independent cancel or session-close RPC; process teardown
is not evidence of remote effect cancellation.

Do not advertise an executor.Executor implementation until the service
can prove durable submission and inspect, preserve ambiguity instead of
replaying non-repeatable operations, correlate the original prompt and
terminal result from persistent evidence, and bound and verify
cancellation/deadlines. Reuse the SQL ledger's ordinary Claim rather than
automatically ReclaimRepeatable for an uncertain Agent invocation.
Keep a real SDK acceptance test as an independent verifier of the
upstream contract. No new scheduler, mirror transcript or Go interface
is introduced by this increment.

References:
[SDK wire protocol](https://github.com/deepseek-ai/deepseek-harness/blob/dsh-v0.2.3-alpha.4/packages/sdk/protocol/README.md)
and [Executor contract](../../../executor/README.md).
