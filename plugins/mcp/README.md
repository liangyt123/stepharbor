# MCP bridge

Independent Go module; build from this directory using its go.mod toolchain. The stdio program connects to a configured StepHarbor service using `STEPHARBOR_URL` and `STEPHARBOR_TOKEN`. It discovers registered capabilities and forwards validated submissions, graph expansion, status, partial/final results and cancellation. It is not a second scheduler and does not execute arbitrary source. See [operator reference](../../skills/stepharbor/references/operator.md) for configuration and contracts, and `bridge_test.go` for protocol tests.
