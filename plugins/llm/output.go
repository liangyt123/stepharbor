// Package llm owns provider-independent typed output validation and retries.
package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/liangyt123/stepharbor/internal/jsoncheck"
)

type OutputConfig struct {
	Timeout            time.Duration
	Structured         bool
	Retries            int
	AllowUnknownFields bool
	OnAttempt          func(int, error)
}

// GenerateJSON shares the validation, deadline and correction policy across
// providers. A transport failure is never retried implicitly.
func GenerateJSON[T any](ctx context.Context, c OutputConfig, prompt string, generate func(context.Context, string, any) (string, error), validators ...func(T) error) (T, error) {
	var zero T
	if c.Timeout <= 0 || c.Retries < 0 || c.Retries > 3 || generate == nil {
		return zero, fmt.Errorf("llm: invalid output configuration")
	}
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	var format any = "json"
	if c.Structured {
		schema, err := Schema[T]()
		if err != nil {
			return zero, err
		}
		format = schema
		if prompt != "" {
			raw, err := json.Marshal(schema)
			if err != nil {
				return zero, err
			}
			prompt += "\nReturn exactly one JSON object matching this schema, with no extra keys: " + string(raw)
		}
	}
	current := prompt
	for attempt := 0; ; attempt++ {
		if c.OnAttempt != nil {
			c.OnAttempt(attempt+1, nil)
		}
		raw, err := generate(ctx, current, format)
		if err != nil {
			return zero, err
		}
		var out T
		dec := json.NewDecoder(strings.NewReader(raw))
		if !c.AllowUnknownFields {
			dec.DisallowUnknownFields()
		}
		first, trailing := jsoncheck.DecodeOne(dec, &out)
		err = first
		if err != nil || strings.TrimSpace(raw) == "null" {
			err = fmt.Errorf("llm: invalid structured response")
		} else if trailing != io.EOF {
			err = fmt.Errorf("llm: trailing structured response")
		} else {
			for _, validate := range validators {
				if validate != nil {
					if cause := validate(out); cause != nil {
						err = fmt.Errorf("llm: output validation: %w", cause)
						break
					}
				}
			}
		}
		if err == nil {
			return out, nil
		}
		if c.OnAttempt != nil {
			c.OnAttempt(attempt+1, err)
		}
		if ctx.Err() != nil {
			return zero, ctx.Err()
		}
		if attempt == c.Retries {
			return zero, err
		}
		current = prompt + "\nThe previous response did not match the requested JSON format or constraints. Correct it: use only the requested keys, valid types and values, no prose outside JSON."
	}
}
