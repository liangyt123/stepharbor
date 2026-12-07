package main

import (
	"context"
	"os"
	"time"

	"github.com/liangyt123/stepharbor/plugins/llm"
)

// Explicit operator configuration; the API key is not a durable job input.
func openReviewModel() (reviewModel, error) {
	endpoint := os.Getenv("STEPHARBOR_REVIEW_ENDPOINT")
	if endpoint == "" {
		endpoint = "http://127.0.0.1:11434/v1/chat/completions"
	}
	cfg := llm.ChatConfig{
		Endpoint: endpoint, Model: os.Getenv("STEPHARBOR_REVIEW_MODEL"), APIKey: os.Getenv("STEPHARBOR_REVIEW_API_KEY"),
		MaxResponseBytes: 1 << 20,
		OutputConfig:     llm.OutputConfig{Timeout: 80 * time.Second, Structured: true, Retries: 1},
	}
	if err := cfg.Validate(); err != nil {
		return reviewModel{}, err
	}
	return reviewModel{
		selectReads: func(ctx context.Context, prompt string, validate func(reviewSelection) error) (reviewSelection, error) {
			return llm.ChatJSON(ctx, cfg, prompt, validate)
		},
		inspect: func(ctx context.Context, prompt string, validate func(reviewAnswer) error) (reviewAnswer, error) {
			return llm.ChatJSON(ctx, cfg, prompt, validate)
		},
	}, nil
}
