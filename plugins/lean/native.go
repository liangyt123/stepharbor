package lean

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// NativeInput contains a Lean proposition, never a shell command. The
// experimental runner uses only an operator-configured isolated backend.
type NativeInput struct {
	Statement string
	Operation string
	Recipe    string
}

func (in NativeInput) Validate() error {
	if !utf8.ValidString(in.Statement) || len(in.Statement) > 8192 || strings.TrimSpace(in.Statement) == "" {
		return fmt.Errorf("Native proposition must contain 1..8192 UTF-8 bytes")
	}
	for _, r := range in.Statement {
		if r < 32 && r != '\t' && r != '\r' && r != '\n' || r == 127 {
			return fmt.Errorf("unsupported native proposition control character")
		}
	}
	switch in.Operation {
	case "formalize":
		if in.Recipe == "" {
			return nil
		}
	case "prove", "refute":
		switch in.Recipe {
		case "simp", "omega", "aesop", "decide", "exact":
			return nil
		}
	}
	return fmt.Errorf("invalid native operation or recipe")
}

// NativeResult is advisory only and cannot be used as a certified proof.
type NativeResult struct {
	Status               string
	ProofStatus          string
	InputSHA256          string
	Statement            string
	ReplayStatus         string   `json:",omitempty"`
	Polarity             string   `json:",omitempty"`
	Recipe               string   `json:",omitempty"`
	Image                string   `json:",omitempty"`
	Axioms               []string `json:",omitempty"`
	CandidateProofSHA256 string   `json:",omitempty"`
}

type Native struct {
	python, script, image string
	Identity              string
}

var nativeImageID = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
var nativeDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)

// OpenNative selects an immutable image and a trusted operator-owned runner.
// It does not run untrusted source on the host or fall back to Project.Check.
func OpenNative(script, image string) (*Native, error) {
	if !nativeImageID.MatchString(image) {
		return nil, fmt.Errorf("native Lean requires immutable local image ID")
	}
	script, err := filepath.Abs(script)
	if err != nil {
		return nil, err
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		return nil, err
	}
	body, err := os.ReadFile(script)
	if err != nil {
		return nil, err
	}
	probe, err := os.ReadFile(filepath.Join(filepath.Dir(script), "..", "..", "..", "plugins", "lean", "native_probe.lean"))
	if err != nil {
		return nil, err
	}
	return &Native{python: python, script: script, image: image, Identity: fmt.Sprintf("%s/%x/%x", image, sha256.Sum256(body), sha256.Sum256(probe))}, nil
}

func (n *Native) Run(ctx context.Context, in NativeInput) (NativeResult, error) {
	if err := in.Validate(); err != nil {
		return NativeResult{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	args := []string{n.script, "--image", n.image, "--operation", in.Operation}
	if in.Recipe != "" {
		args = append(args, "--recipe", in.Recipe)
	}
	cmd := exec.CommandContext(ctx, n.python, args...)
	// Interrupt the supervisor so its finally block removes the container.
	// Bound cleanup separately; the supervisor itself has a container timeout.
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 30 * time.Second
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "LANG=C.UTF-8"}
	cmd.Stdin = strings.NewReader(in.Statement)
	var out, diagnostics boundedLeanOutput
	cmd.Stdout, cmd.Stderr = &out, &diagnostics
	err := cmd.Run()
	if ctx.Err() != nil {
		return NativeResult{}, ctx.Err()
	}
	if err != nil {
		return NativeResult{}, fmt.Errorf("native Lean runner: %w: %.2048s", err, diagnostics.buffer.String())
	}
	return decodeNativeResult(out.buffer.String(), n.image, in)
}

func decodeNativeResult(raw, image string, in NativeInput) (NativeResult, error) {
	var r NativeResult
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return NativeResult{}, fmt.Errorf("native Lean result: %w", err)
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return NativeResult{}, fmt.Errorf("trailing native Lean result")
	}
	if r.ProofStatus != "unverified" || r.InputSHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(in.Statement))) || strings.TrimSpace(r.Statement) == "" {
		return NativeResult{}, fmt.Errorf("invalid native Lean result binding")
	}
	if in.Operation == "formalize" {
		if r.Status != "advisory" || r.ReplayStatus != "" || r.Polarity != "" || r.Recipe != "" || r.Image != "" || len(r.Axioms) != 0 || r.CandidateProofSHA256 != "" {
			return NativeResult{}, fmt.Errorf("invalid native formalization result")
		}
		return r, nil
	}
	if r.Status != "experimental" || r.ReplayStatus != "matched" || r.Polarity != in.Operation || r.Recipe != in.Recipe || r.Image != image || !nativeDigest.MatchString(r.CandidateProofSHA256) {
		return NativeResult{}, fmt.Errorf("invalid native replay result")
	}
	for _, a := range r.Axioms {
		switch a {
		case "propext", "Classical.choice", "Quot.sound":
		default:
			return NativeResult{}, fmt.Errorf("unapproved native axiom")
		}
	}
	return r, nil
}
