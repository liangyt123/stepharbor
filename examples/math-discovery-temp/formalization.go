package main

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"stepharbor/plugins/llm/ollama"
)

type Draft struct {
	Statement, Explanation   string
	Assumptions, Limitations []string
}
type DraftReport struct {
	Kind, Topic, Status, ProofStatus, StatementSHA256 string
	Draft                                             Draft
}

func validText(s string, n int) bool {
	return strings.TrimSpace(s) != "" && utf8.ValidString(s) && utf8.RuneCountInString(s) <= n && strings.IndexFunc(s, unicode.IsControl) < 0
}
func reviewDraft(topic string, d Draft) (DraftReport, error) {
	r := DraftReport{Kind: "formalization-draft", Topic: topic, Status: "unsupported", ProofStatus: "unverified", Draft: d}
	if !validText(topic, 1000) || !validText(d.Explanation, 1500) {
		return r, fmt.Errorf("invalid question or explanation")
	}
	for _, values := range [][]string{d.Assumptions, d.Limitations} {
		if len(values) > 8 {
			return r, fmt.Errorf("excess metadata")
		}
		for _, v := range values {
			if !validText(v, 300) {
				return r, fmt.Errorf("invalid metadata")
			}
		}
	}
	if d.Statement != "" {
		if strings.TrimSpace(d.Statement) != d.Statement {
			return r, fmt.Errorf("invalid proposition whitespace")
		}
		if err := validateStatement(d.Statement); err != nil {
			return r, err
		}
		r.Status = "needs-review"
		r.StatementSHA256 = digest(d.Statement)
	}
	return r, nil
}
func formalize(ctx context.Context, c Config, topic string) (DraftReport, error) {
	if !validText(topic, 1000) {
		return DraftReport{}, fmt.Errorf("question must contain 1–1000 characters without controls")
	}
	d, err := ollama.GenerateJSON[Draft](ctx, ollama.Config{Endpoint: c.Endpoint, Timeout: 300 * time.Second, MaxResponseBytes: 1 << 20}, map[string]any{"model": c.Model, "keep_alive": "2m", "think": true, "options": map[string]any{"num_ctx": 8192, "num_predict": 4096}, "prompt": "Translate the public mathematics question into one single-line Lean 4 proposition using arithmetic and logic, NOT executable code or a proof. Preserve domains, quantifiers, hypotheses and conclusion. Return JSON Statement, Explanation, Assumptions, Limitations. Explicitly note proof-method constraints that the proposition cannot express. If unsupported, return empty Statement and explain. Human review is mandatory. Question: " + topic})
	if err != nil {
		return DraftReport{}, err
	}
	return reviewDraft(topic, d)
}
