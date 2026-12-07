// Package ollama adapts the local Ollama generate protocol to typed,
// bounded JSON outputs. The caller owns prompts, models and domain validation.
package ollama

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"stepharbor/src/httpkit"
)

type Config struct {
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
	if cfg.Timeout <= 0 || cfg.Retries < 0 || cfg.Retries > 3 {
		return zero, fmt.Errorf("ollama: positive timeout and retries in 0..3 required")
	}
	ctx, cancel := context.WithTimeout(ctx, cfg.Timeout)
	defer cancel()
	body := make(map[string]any, len(request)+2)
	for key, value := range request {
		body[key] = value
	}
	body["stream"] = false
	body["format"] = "json"
	if cfg.Structured {
		schema, err := outputSchema[T]()
		if err != nil {
			return zero, err
		}
		body["format"] = schema
	}
	client, err := httpkit.NewJSONClient(httpkit.JSONConfig{
		BaseURL: cfg.Endpoint, Timeout: cfg.Timeout, MaxResponseBytes: cfg.MaxResponseBytes,
		Client: &http.Client{Timeout: cfg.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	})
	if err != nil {
		return zero, err
	}
	defer client.Close()
	prompt, _ := request["prompt"].(string)
	if cfg.Structured && prompt != "" {
		raw, err := json.Marshal(body["format"])
		if err != nil {
			return zero, err
		}
		prompt += "\nReturn exactly one JSON object matching this schema, with no extra keys: " + string(raw)
		body["prompt"] = prompt
	}
	for attempt := 0; ; attempt++ {
		if cfg.OnAttempt != nil {
			cfg.OnAttempt(attempt+1, nil)
		}
		var envelope struct{ Response string }
		if err := client.CallJSON(ctx, "", body, &envelope); err != nil {
			return zero, err
		}
		var out T
		decoder := json.NewDecoder(strings.NewReader(envelope.Response))
		if !cfg.AllowUnknownFields {
			decoder.DisallowUnknownFields()
		}
		err := decoder.Decode(&out)
		if err != nil {
			err = fmt.Errorf("ollama: invalid structured response: %w", err)
		} else if decoder.Decode(new(any)) != io.EOF {
			err = fmt.Errorf("ollama: trailing structured response")
		} else {
			for _, validate := range validators {
				if validate != nil {
					if cause := validate(out); cause != nil {
						err = fmt.Errorf("ollama: output validation: %w", cause)
						break
					}
				}
			}
		}
		if err == nil {
			return out, nil
		}
		if cfg.OnAttempt != nil {
			cfg.OnAttempt(attempt+1, err)
		}
		if ctx.Err() != nil {
			return zero, ctx.Err()
		}
		if attempt == cfg.Retries {
			return zero, err
		}
		// Do not feed untrusted previous output or error text back into the prompt.
		body["prompt"] = prompt + "\nThe previous response did not match the requested JSON format or constraints. Correct it: use only the requested keys, valid types and values, no prose outside JSON."
	}
}
