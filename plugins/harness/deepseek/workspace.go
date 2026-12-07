// Package deepseek provides an optional read-only native tool adapter.
package deepseek

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"stepharbor/plugins/harness"
)

const WorkspaceTool = "load_workspace_dependencies"
const limit = 8192

// Workspace refers to a trusted, preinstalled Node host and a read-only payload.
// It does not install packages or execute model-generated code.
type Workspace struct{ node, host, payload string }

var _ harness.Tool = (*Workspace)(nil)

func NewWorkspace(node, host, payload string) (*Workspace, error) {
	for i, p := range []string{node, host, payload} {
		if !filepath.IsAbs(p) {
			return nil, errors.New("deepseek: absolute configured paths required")
		}
		info, err := os.Stat(p)
		if err != nil {
			return nil, fmt.Errorf("deepseek: invalid configured path: %w", err)
		}
		if (i < 2 && !info.Mode().IsRegular()) || (i == 2 && !info.IsDir()) {
			return nil, errors.New("deepseek: invalid configured path type")
		}
	}
	return &Workspace{node: node, host: host, payload: payload}, nil
}

type request struct {
	ID        string `json:"id"`
	Operation string `json:"operation"`
}
type response struct {
	ID     string          `json:"id"`
	Name   string          `json:"name"`
	Text   *string         `json:"text,omitempty"`
	Schema json.RawMessage `json:"schema,omitempty"`
}

// Describe retrieves the actual upstream tool schema through Cordis.
func (w *Workspace) Describe(ctx context.Context) (json.RawMessage, error) {
	res, err := w.call(ctx, request{"describe", "describe"})
	if err != nil {
		return nil, err
	}
	if len(res.Schema) == 0 || res.Text != nil {
		return nil, errors.New("deepseek: missing tool schema")
	}
	var schema struct {
		Name       string `json:"name"`
		Parameters struct {
			Type string `json:"type"`
		} `json:"parameters"`
	}
	if json.Unmarshal(res.Schema, &schema) != nil || schema.Name != WorkspaceTool || schema.Parameters.Type != "object" {
		return nil, errors.New("deepseek: unexpected tool schema")
	}
	return res.Schema, nil
}

// Execute accepts only the upstream read-only workspace query with empty JSON
// arguments. Replaying the same call reads metadata again, not a durable receipt.
func (w *Workspace) Execute(ctx context.Context, key string, a harness.Action) (string, error) {
	var args map[string]json.RawMessage
	if a.Kind != WorkspaceTool || key == "" || len(key) > 200 || len(a.Input) > limit || json.Unmarshal([]byte(a.Input), &args) != nil || args == nil || len(args) != 0 {
		return "", errors.New("deepseek: unsupported tool or arguments")
	}
	res, err := w.call(ctx, request{key, "invoke"})
	if err != nil {
		return "", err
	}
	if res.Text == nil || len(*res.Text) > limit || len(res.Schema) != 0 {
		return "", errors.New("deepseek: invalid tool result")
	}
	return *res.Text, nil
}

func (w *Workspace) call(ctx context.Context, r request) (response, error) {
	if w == nil || w.node == "" {
		return response{}, errors.New("deepseek: unconfigured workspace adapter")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return response{}, err
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return response{}, err
	}
	cmd := exec.CommandContext(ctx, w.node, w.host, w.payload)
	cmd.Dir = filepath.Dir(w.host)
	cmd.Env = []string{} // no implicit credential or plugin environment forwarding
	cmd.Stdin = bytes.NewReader(raw)
	cmd.WaitDelay = time.Second
	var out, diagnostics boundedBuffer
	cmd.Stdout, cmd.Stderr = &out, &diagnostics
	err = cmd.Run()
	if ctx.Err() != nil {
		return response{}, ctx.Err()
	}
	if out.overflow || diagnostics.overflow {
		return response{}, errors.New("deepseek: host output exceeds limit")
	}
	if err != nil {
		return response{}, fmt.Errorf("deepseek: host failed: %w", err)
	}
	var res response
	if err := json.Unmarshal(out.buffer.Bytes(), &res); err != nil {
		return response{}, errors.New("deepseek: invalid host response")
	}
	if res.ID != r.ID || res.Name != WorkspaceTool {
		return response{}, errors.New("deepseek: response identity mismatch")
	}
	return res, nil
}

// Bound both streams while draining the child; never surface diagnostics that
// may contain operator-local paths. No new process scheduler is introduced.
type boundedBuffer struct {
	buffer   bytes.Buffer
	overflow bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	room := 65536 - b.buffer.Len()
	if len(p) > room {
		b.overflow = true
		p = p[:room]
	}
	_, _ = b.buffer.Write(p)
	return n, nil
}
