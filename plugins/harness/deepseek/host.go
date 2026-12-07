// Package deepseek connects a reviewed standalone Cordis tool profile to Harness.
package deepseek

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"time"

	"stepharbor/plugins/harness"
)

const limit = 8192
const profileLimit = 16384

var packageName = regexp.MustCompile(`^@deepseek-ai/dsh-[a-z0-9-]+$`)
var toolName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

// Host owns a snapshot of a trusted, operator-reviewed read-only tool profile.
// Package installation and review are explicit, not driven by model output.
type Host struct {
	node, host string
	profile    json.RawMessage
	tools      map[string]bool
}

var _ harness.Tool = (*Host)(nil)

type profile struct {
	Plugins []struct {
		Package string          `json:"package"`
		Config  json.RawMessage `json:"config"`
	} `json:"plugins"`
	Tools []string `json:"tools"`
}

// Open reads the profile once; later file edits cannot change a running plan.
func Open(node, host, profilePath string) (*Host, error) {
	for _, p := range []string{node, host, profilePath} {
		if !filepath.IsAbs(p) {
			return nil, errors.New("deepseek: absolute configured paths required")
		}
		info, err := os.Stat(p)
		if err != nil {
			return nil, fmt.Errorf("deepseek: invalid configured path: %w", err)
		}
		if !info.Mode().IsRegular() {
			return nil, errors.New("deepseek: regular configured files required")
		}
	}
	file, err := os.Open(profilePath)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, profileLimit+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > profileLimit {
		return nil, errors.New("deepseek: profile exceeds limit")
	}
	var p profile
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&p) != nil || dec.Decode(new(any)) != io.EOF || len(p.Plugins) == 0 || len(p.Plugins) > 8 || len(p.Tools) == 0 || len(p.Tools) > 32 {
		return nil, errors.New("deepseek: invalid profile")
	}
	packages := map[string]bool{}
	for _, plugin := range p.Plugins {
		var cfg map[string]json.RawMessage
		if !packageName.MatchString(plugin.Package) || packages[plugin.Package] || json.Unmarshal(plugin.Config, &cfg) != nil || cfg == nil {
			return nil, errors.New("deepseek: invalid plugin reference or config")
		}
		packages[plugin.Package] = true
	}
	tools := map[string]bool{}
	for _, name := range p.Tools {
		if !toolName.MatchString(name) || tools[name] || name == "answer" || name == "run_code" {
			return nil, errors.New("deepseek: invalid tool allowlist")
		}
		tools[name] = true
	}
	// Re-encode the decoded profile so Go and Node consume the same fields.
	snapshot, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	return &Host{node: node, host: host, profile: snapshot, tools: tools}, nil
}

type request struct {
	ID        string          `json:"id"`
	Operation string          `json:"operation"`
	Name      string          `json:"name,omitempty"`
	Args      json.RawMessage `json:"args,omitempty"`
	Profile   json.RawMessage `json:"profile"`
}
type response struct {
	ID      string            `json:"id"`
	Name    string            `json:"name,omitempty"`
	Text    *string           `json:"text,omitempty"`
	Schemas []json.RawMessage `json:"schemas,omitempty"`
}

// Describe returns the actual upstream schemas for the entire configured allowlist.
func (h *Host) Describe(ctx context.Context) ([]json.RawMessage, error) {
	res, err := h.call(ctx, request{ID: "describe", Operation: "describe"})
	if err != nil {
		return nil, err
	}
	if len(res.Schemas) != len(h.tools) || res.Text != nil || res.Name != "" {
		return nil, errors.New("deepseek: incomplete tool schemas")
	}
	seen := map[string]bool{}
	for _, raw := range res.Schemas {
		var schema struct {
			Name       string `json:"name"`
			Parameters struct {
				Type string `json:"type"`
			} `json:"parameters"`
		}
		if json.Unmarshal(raw, &schema) != nil || !h.tools[schema.Name] || seen[schema.Name] || schema.Parameters.Type != "object" {
			return nil, errors.New("deepseek: unexpected tool schema")
		}
		seen[schema.Name] = true
	}
	return res.Schemas, nil
}

// Execute forwards only configured tools and bounded JSON objects. The upstream
// pipeline validates the tool schema. Only repeatable read-only profiles are supported.
func (h *Host) Execute(ctx context.Context, key string, a harness.Action) (string, error) {
	var args map[string]json.RawMessage
	if h == nil || !h.tools[a.Kind] || key == "" || len(key) > 200 || len(a.Input) > limit || json.Unmarshal([]byte(a.Input), &args) != nil || args == nil {
		return "", errors.New("deepseek: unsupported tool or arguments")
	}
	res, err := h.call(ctx, request{ID: key, Operation: "invoke", Name: a.Kind, Args: json.RawMessage(a.Input)})
	if err != nil {
		return "", err
	}
	if res.Name != a.Kind || res.Text == nil || len(*res.Text) > limit || len(res.Schemas) != 0 {
		return "", errors.New("deepseek: invalid tool result")
	}
	return *res.Text, nil
}

func (h *Host) call(ctx context.Context, r request) (response, error) {
	if h == nil || h.node == "" {
		return response{}, errors.New("deepseek: unconfigured host adapter")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return response{}, err
	}
	r.Profile = h.profile
	raw, err := json.Marshal(r)
	if err != nil {
		return response{}, err
	}
	cmd := exec.CommandContext(ctx, h.node, h.host)
	cmd.Dir = filepath.Dir(h.host)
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
	if json.Unmarshal(out.buffer.Bytes(), &res) != nil {
		return response{}, errors.New("deepseek: invalid host response")
	}
	if res.ID != r.ID {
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
