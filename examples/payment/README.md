# Payment workflow

[简体中文](README.zh-CN.md)

Learn durable payment orchestration using a simulated channel and fake money. No real payment credentials or funds are involved.

```sh
go run ./examples/payment
go run ./examples/payment -timeout-demo
go test -v ./examples/payment
```

Requires Go 1.24+, CGO and a C compiler.

## Flow

```mermaid
flowchart TD
  A[Validate order] --> B[Idempotent channel submission]
  B --> C[Durable wait]
  C --> D[Callback or timeout]
  D --> E[Inspect authoritative channel]
  E -->|Paid| F[Atomic receipt and terminal checkpoint]
  E -->|Pending| G[Unknown result]
  G --> H[Separate reconciliation job]
  H --> E
  F --> I[Separate refund workflow]
```

Merchant and channel use separate SQLite files. Domain code owns amounts, identities, payment decisions and cumulative refund limits. StepHarbor provides durable waits, execution, recovery and atomic SQL receipt/terminal commits. A callback is only a wake-up hint; timeout is not a decline and never creates a fresh charge.

## Read the code

- `main.go`: bind three workflows, run normal payment and refunds; optional `-timeout-demo` demonstrates timeout reconciliation.
- `payment.go`: validation, asynchronous wait, inspection and separate reconciliation.
- `provider.go`: simulated channel, persistent idempotency, immutable decisions and refund cap.
- `ledger.go`: unique receipts committed with terminal workflow state in one SQL transaction.
- `refund.go`: independent refund workflow with stable refund ID.
- `payment_test.go`: SQLite integration tests, restart, duplicate provider requests, repeated reconciliation and over-refund rejection.

Expected output:

```text
Payment: paid
Refund: 2500 minor units
Refund: 7500 minor units
Journal: 3 entries; net=0 minor units
Payment demo complete
```

## Boundaries

Educational demo, not production payment software. Amounts are integer USD minor units; the journal is single-entry receipts, not double-entry accounting. Reconciliation is explicitly submitted, not a scheduled sweep; unknown results can be queried again with a new reconciliation job ID. The mock channel serializes writes within one process; a real provider must enforce durable idempotency and concurrency constraints. Production needs order authorization, risk controls, signature verification, replay protection, scheduled reconciliation, audit, accounting and reliable notifications. A local transaction cannot undo external charges or refunds. Channel cancellation is distinct from workflow cancellation. Restart tests close and reopen the application; they do not inject abrupt process crashes.

## Application contract

The restart test uses a short lease to exercise recovery when an external payment request exists but its local wait checkpoint may not yet be committed. Production leases must cover normal execution; unknown outcomes are reconciled by querying, not charging again.

The optional timeout demo retains the four-entry journal (net 5000 minor units); tests exercise both modes.
