# Ollama typed generation

`GenerateJSON[T]` adapts the Ollama nonstreaming generation envelope to a typed
Go result using the existing `src/httpkit.JSONClient`. It enforces response
size, timeout, no redirects, unknown-field rejection and a single embedded
JSON value. The caller supplies the endpoint, model, prompt and model-specific
options, then validates domain constraints. Transport errors are returned
without retries. No new model downloads or external services are introduced.

```go
result, err := ollama.GenerateJSON[MyOutput](ctx,
    ollama.Config{Endpoint: endpoint, Timeout: time.Minute},
    map[string]any{"model": model, "prompt": prompt})
```

The adapter does not certify correctness or make model output safe to execute.
