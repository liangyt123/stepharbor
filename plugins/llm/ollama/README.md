# Ollama typed generation

`GenerateJSON[T]` adapts the Ollama nonstreaming generation envelope to a typed
Go result using the existing `src/httpkit.JSONClient`. It enforces response
size, timeout, no redirects, unknown-field rejection and a single embedded
JSON value. The caller supplies the endpoint, model, prompt and model-specific
options, then validates domain constraints. `Config.Endpoint` must be the
full generation URL, for example `http://127.0.0.1:11434/api/generate`.
The URL is used as supplied; a host-only URL does not automatically gain
`/api/generate`. Custom full generation URLs remain supported. Transport errors are returned
without retries. No new model downloads or external services are introduced.

```go
result, err := ollama.GenerateJSON[MyOutput](ctx,
    ollama.Config{Endpoint: "http://127.0.0.1:11434/api/generate", Timeout: time.Minute},
    map[string]any{"model": model, "prompt": prompt})
```

The adapter does not certify correctness or make model output safe to execute.

Opt in to type-derived JSON Schema with `Structured: true` for plain
acyclic DTOs, and `Retries: 2` for at most two corrections after malformed or
invalid output. Use `schema:"required"` to mark required keys in the generated
schema; the schema is generation guidance, not a substitute for Go validation.
Optional typed validator callbacks run after decoding, within the same deadline.
Strict unknown-field decoding remains the default; `AllowUnknownFields: true`
is an explicit opt-out. Model-specific thinking options remain in the request
map. Transport failures are not retried. Servers must support schema-valued
Ollama format for structured mode; JSON-only mode remains available.

Math discovery uses structured mode with two correction attempts and
validates exploration replies before accepting them. Failed DAG nodes now
include the persisted underlying error. Start a new run ID after a terminal failure.
