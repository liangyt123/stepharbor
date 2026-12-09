// Package ollama adapts the local Ollama generate protocol to typed,
// bounded JSON outputs. The caller owns prompts, models and domain validation.
package ollama

import (
	"context"
	"net/http"
	"time"

	"github.com/liangyt123/stepharbor/plugins/llm"
	"github.com/liangyt123/stepharbor/src/httpkit"
)

type Config struct {
	// Endpoint is the full generation URL, e.g. http://127.0.0.1:11434/api/generate.
	// GenerateJSON uses it as supplied; it does not append a path.
	Endpoint           string
	Timeout            time.Duration
	MaxResponseBytes   int64
	Structured         bool                           // Request a schema for the output type.
	Retries            int                            // Additional attempts after output errors (0..3).
	AllowUnknownFields bool                           // Opt out of strict decoding explicitly.
	OnAttempt          func(attempt int, cause error) // nil cause announces start; nonnil reports rejection.
}

// GenerateJSON requests nonstreaming output. Only decoding and caller
// validation failures are retried; transport errors are returned immediately.
// The deadline and response limit bound the whole operation and each response,
// respectively. The caller's request map is never mutated.
func GenerateJSON[T any](ctx context.Context, cfg Config, request map[string]any, validators ...func(T) error) (T, error) {
	var zero T
	client, err := httpkit.NewJSONClient(httpkit.JSONConfig{
		BaseURL: cfg.Endpoint, Timeout: cfg.Timeout, MaxResponseBytes: cfg.MaxResponseBytes,
		Client: &http.Client{Timeout: cfg.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	})
	if err != nil {
		return zero, err
	}
	defer client.Close()
	body := make(map[string]any, len(request)+2)
	for k, v := range request {
		body[k] = v
	}
	body["stream"] = false
	prompt, _ := request["prompt"].(string)
	return llm.GenerateJSON(ctx, llm.OutputConfig{Timeout: cfg.Timeout, Structured: cfg.Structured, Retries: cfg.Retries, AllowUnknownFields: cfg.AllowUnknownFields, OnAttempt: cfg.OnAttempt}, prompt, func(ctx context.Context, p string, format any) (string, error) {
		body["format"] = format
		if p != "" {
			body["prompt"] = p
		}
		var envelope struct{ Response string }
		err := client.CallJSON(ctx, "", body, &envelope)
		return envelope.Response, err
	}, validators...)
}
