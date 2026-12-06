package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// A draft is only a translation proposal. It has not been elaborated by
// Lean or checked for semantic equivalence to the user's question.
type FormalizationDraft struct {
	Statement   string
	Explanation string
	Assumptions []string
	Limitations []string
}

type FormalizationReport struct {
	Kind            string
	Topic           string
	Model           string
	Status          string
	Draft           *FormalizationDraft
	StatementSHA256 string
	ProofStatus     string
}

func validDraftText(s string, limit int) bool {
	return strings.TrimSpace(s) != "" && utf8.ValidString(s) && utf8.RuneCountInString(s) <= limit &&
		strings.IndexFunc(s, unicode.IsControl) < 0
}

func validateFormalizationDraft(d FormalizationDraft) error {
	if err := validateProposition(d.Statement); err != nil {
		return err
	}
	if strings.TrimSpace(d.Statement) != d.Statement || !validDraftText(d.Explanation, 1500) || len(d.Assumptions) > 8 || len(d.Limitations) > 8 {
		return fmt.Errorf("invalid formalization explanation or metadata")
	}
	for _, values := range [][]string{d.Assumptions, d.Limitations} {
		for _, value := range values {
			if !validDraftText(value, 300) {
				return fmt.Errorf("invalid formalization metadata")
			}
		}
	}
	// The existing proposition validator is a lexical filter, not a
	// sandbox. Do not elaborate or run a model-proposed expression here.
	return nil
}

func formalizeQuestion(ctx context.Context, model, topic string) (FormalizationReport, error) {
	if !validDraftText(topic, 1000) {
		return FormalizationReport{}, fmt.Errorf("question must contain 1–1000 characters without control characters")
	}
	payload := map[string]any{
		"model": model, "stream": false, "format": "json", "keep_alive": 0,
		"options": map[string]any{"num_ctx": 4096, "num_predict": 1024},
		"prompt":  "Translate the user's public mathematics question into ONE Lean 4 proposition (not a theorem declaration, program or proof). Preserve quantifiers, domains, hypotheses and conclusion. Do not simplify to a different goal. A proof-method constraint (such as elementary proof) is not encoded by a proposition; explicitly list that limitation. Return JSON with Statement (single-line proposition using ordinary arithmetic and logic notation), Explanation (plain-language reading in the user's language), Assumptions (array), Limitations (array). If the question is open-ended, ambiguous, or cannot be expressed in the restricted notation, return an empty Statement and explain why. No executable code, tactics, imports, axioms or proof. Question: " + topic,
	}
	applyThinkingOptions(payload, model, true)
	raw, err := json.Marshal(payload)
	if err != nil {
		return FormalizationReport{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ollamaURL()+"/api/generate", bytes.NewReader(raw))
	if err != nil {
		return FormalizationReport{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 300 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return FormalizationReport{}, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return FormalizationReport{}, fmt.Errorf("formalization: Ollama status %d", res.StatusCode)
	}
	var response struct{ Response string }
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&response); err != nil {
		return FormalizationReport{}, err
	}
	var draft FormalizationDraft
	decoder := json.NewDecoder(strings.NewReader(response.Response))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&draft); err != nil {
		return FormalizationReport{}, fmt.Errorf("invalid formalization response: %w", err)
	}
	if decoder.Decode(new(any)) != io.EOF {
		return FormalizationReport{}, fmt.Errorf("trailing formalization JSON")
	}
	report := FormalizationReport{Kind: "formalization-draft", Topic: topic, Model: model, Status: "needs-review", ProofStatus: "unverified"}
	if draft.Statement == "" {
		report.Status = "unsupported"
		if !validDraftText(draft.Explanation, 1500) {
			return FormalizationReport{}, fmt.Errorf("missing explanation for unsupported question")
		}
		if len(draft.Assumptions) != 0 || len(draft.Limitations) != 0 {
			for _, values := range [][]string{draft.Assumptions, draft.Limitations} {
				if len(values) > 8 {
					return FormalizationReport{}, fmt.Errorf("excessive formalization metadata")
				}
				for _, value := range values {
					if !validDraftText(value, 300) {
						return FormalizationReport{}, fmt.Errorf("invalid formalization metadata")
					}
				}
			}
		}
	} else {
		if err := validateFormalizationDraft(draft); err != nil {
			return FormalizationReport{}, fmt.Errorf("rejected formalization: %w", err)
		}
		report.StatementSHA256 = sourceDigest(draft.Statement)
	}
	report.Draft = &draft
	return report, nil
}
