package llm

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/liangyt123/stepharbor/src/httpkit"
)

// ChatConfig selects an operator-configured OpenAI-compatible endpoint.
// APIKey is never included in a prompt, persisted job, or URL.
type ChatConfig struct {
	OutputConfig
	Endpoint, APIKey, Model string
	MaxResponseBytes        int64
	TokenLimitField         string // max_tokens or max_completion_tokens
}

func (c ChatConfig) Validate() error {
	u, err := url.Parse(c.Endpoint)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.TrimSpace(c.Model) == "" {
		return fmt.Errorf("llm: invalid chat endpoint or model")
	}
	host := u.Hostname()
	loopback := host == "localhost" || net.ParseIP(host) != nil && net.ParseIP(host).IsLoopback()
	if u.Scheme != "https" && !(u.Scheme == "http" && loopback) {
		return fmt.Errorf("llm: HTTPS or loopback HTTP required")
	}
	if !loopback && c.APIKey == "" {
		return fmt.Errorf("llm: API key required for remote endpoint")
	}
	if c.TokenLimitField != "" && c.TokenLimitField != "max_tokens" && c.TokenLimitField != "max_completion_tokens" {
		return fmt.Errorf("llm: invalid token limit field")
	}
	if strings.ContainsAny(c.APIKey, "\r\n") {
		return fmt.Errorf("llm: invalid API key")
	}
	return nil
}

type bearerTransport struct{ key string }

func (t bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	copy := r.Clone(r.Context())
	if t.key != "" {
		copy.Header.Set("Authorization", "Bearer "+t.key)
	}
	return http.DefaultTransport.RoundTrip(copy)
}

// ChatJSON uses the common nonstreaming chat-completions JSON-object mode.
// Schema is included in the prompt and enforced by the shared typed decoder;
// provider-specific strict JSON-schema features are deliberately not required.
func ChatJSON[T any](ctx context.Context, c ChatConfig, prompt string, validators ...func(T) error) (T, error) {
	var zero T
	if err := c.Validate(); err != nil {
		return zero, err
	}
	client, err := httpkit.NewJSONClient(httpkit.JSONConfig{
		BaseURL: c.Endpoint, Timeout: c.Timeout, MaxResponseBytes: c.MaxResponseBytes,
		Client: &http.Client{Timeout: c.Timeout, Transport: bearerTransport{c.APIKey}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	})
	if err != nil {
		return zero, err
	}
	defer client.Close()
	return GenerateJSON(ctx, c.OutputConfig, prompt, func(ctx context.Context, p string, _ any) (string, error) {
		body := map[string]any{"model": c.Model, "stream": false, "messages": []map[string]string{{"role": "user", "content": p}}, "response_format": map[string]string{"type": "json_object"}}
		field := c.TokenLimitField
		if field == "" {
			field = "max_tokens"
		}
		body[field] = 4096
		var envelope struct {
			Choices []struct {
				Message      struct{ Content string }
				FinishReason string `json:"finish_reason"`
			}
		}
		if err := client.CallJSON(ctx, "", body, &envelope); err != nil {
			return "", err
		}
		if len(envelope.Choices) != 1 || envelope.Choices[0].FinishReason == "length" || envelope.Choices[0].FinishReason == "content_filter" {
			return "", fmt.Errorf("llm: incomplete chat response")
		}
		return envelope.Choices[0].Message.Content, nil
	}, validators...)
}
