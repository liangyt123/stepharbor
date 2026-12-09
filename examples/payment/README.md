# Payment service

**[View generated architecture online](https://liangyt123.github.io/stepharbor/architecture-payment.html)** · [All example architectures](https://liangyt123.github.io/stepharbor/architectures.html)

Regenerate locally from the repository root: `python3 scripts/generate-example-architecture.py --example payment`. Open the generated local file `architecture/architecture.html` in a browser. The online preview reflects the latest successfully deployed main build; local generation reflects your current checkout.

[简体中文](README.zh-CN.md)

Start the local fake-money service. Startup creates separate merchant and simulated channel databases; no charges or refunds are initiated automatically. PAYMENT_DIR selects persistent storage.

```sh
go run ./examples/payment
curl -fsS http://127.0.0.1:8094/payments -H 'Content-Type: application/json' -d '{"id":"p1","amount":10000,"currency":"USD"}'
# Retry only when the simulated channel returns 404 (request not received yet).
curl -fsS http://127.0.0.1:8094/demo/channel/p1/decision -H 'Content-Type: application/json' -d '{"status":"paid"}'
curl -fsS http://127.0.0.1:8094/payments/p1
curl -fsS http://127.0.0.1:8094/refunds -H 'Content-Type: application/json' -d '{"id":"r1","orderId":"p1","amount":2500}'
curl -fsS http://127.0.0.1:8094/refunds/r1
go test -v ./examples/payment
```

POST /reconciliations accepts an ID and orderId, and GET /reconciliations/{id} returns the result. It queries rather than charges. POST admission atomically stores request identity and the job, returns 202, and rejects conflicting retries. GET returns 202 while pending and 200 for terminal state. Channel decisions are immutable and persist separately; callbackAccepted=false requires checking the payment or reconciling. Amounts are USD minor units. The callback is a wake-up hint, not proof of settlement.

HTTP tests exercise admission, duplicates, simulated channel callback, refund and reconciliation. Existing timeout and restart scenarios remain tests. This is loopback-only educational software with fake money, no authentication, real payment credentials or production accounting.
