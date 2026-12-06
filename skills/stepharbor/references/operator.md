# Operator reference

A local service must already be running, configured by its operator. Obtain its loopback address and token through an approved secret mechanism, not a chat transcript. Never echo the token or put it in request files.

CLI: stepharbor call request.json (or stdin). Request fields: operation, capability, run_id, nodes, reason. Each node has id, input and optional depends_on. Operations: list, describe, validate, submit, create, append, seal, status, result, cancel. First list capabilities, then describe the selected name. Validate checks a proposed new graph without persisting it; append rechecks existing topology in storage. Submit seals immediately; create opens a graph. Result is nonblocking and returns not_ready until sealed and terminal. Inspect response.error.code and response.data, not just exit status.

Example request:
```json
{"operation":"submit","capability":"sum","run_id":"diamond-001","nodes":[{"id":"a","input":1},{"id":"b","input":2,"depends_on":["a"]},{"id":"c","input":3,"depends_on":["a"]},{"id":"d","input":4,"depends_on":["b","c"]}]}
```

The bundled sum capability is a demonstration, not an arbitrary computation executor. Other capabilities must be registered by application developers.
