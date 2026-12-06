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
	Endpoint         string
	Timeout          time.Duration
	MaxResponseBytes int64
}

// GenerateJSON requests a single nonstreaming response and decodes the
// embedded JSON strictly. Transport, deadlines, network resource scopes and
// response bounds are handled by the existing core JSON client. No retries,
// model installation, or interpretation of generated content are performed.
func GenerateJSON[T any](ctx context.Context, cfg Config, request map[string]any) (T, error) {
	var out T
	if cfg.Timeout <= 0 {
		return out, fmt.Errorf("ollama: positive timeout required")
	}
	body := make(map[string]any, len(request)+2)
	for key, value := range request {
		body[key] = value
	}
	body["stream"] = false
	body["format"] = "json"
	client, err := httpkit.NewJSONClient(httpkit.JSONConfig{
		BaseURL: cfg.Endpoint, Timeout: cfg.Timeout, MaxResponseBytes: cfg.MaxResponseBytes,
		Client: &http.Client{Timeout: cfg.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	})
	if err != nil {
		return out, err
	}
	var envelope struct{ Response string }
	if err := client.CallJSON(ctx, "", body, &envelope); err != nil {
		return out, err
	}
	decoder := json.NewDecoder(strings.NewReader(envelope.Response))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&out); err != nil {
		return out, fmt.Errorf("ollama: invalid structured response: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return out, fmt.Errorf("ollama: trailing structured response")
	}
	return out, nil
}
