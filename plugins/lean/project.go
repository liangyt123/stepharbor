package lean

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// Project describes a trusted prepared Lake project. It owns no process.
type Project struct {
	Dir      string
	Lake     string
	Identity string
}

// OpenProject identifies a prepared, trusted Lake project. The identity
// covers configuration files, not arbitrary modifications to dependencies.
func OpenProject(project string) (*Project, error) {
	dir, err := filepath.Abs(project)
	if err != nil {
		return nil, err
	}
	lake, err := exec.LookPath("lake")
	if err != nil {
		return nil, fmt.Errorf("Lean lake executable: %w", err)
	}
	toolchain, err := os.ReadFile(filepath.Join(dir, "lean-toolchain"))
	if err != nil {
		return nil, fmt.Errorf("Lean project toolchain: %w", err)
	}
	manifest, err := os.ReadFile(filepath.Join(dir, "lake-manifest.json"))
	if err != nil {
		return nil, fmt.Errorf("prepare Lean project with lake update: %w", err)
	}
	config, err := os.ReadFile(filepath.Join(dir, "lakefile.toml"))
	if err != nil {
		return nil, fmt.Errorf("Lean project configuration: %w", err)
	}
	identity := fmt.Sprintf("%x/%x/%x", sha256.Sum256(toolchain), sha256.Sum256(manifest), sha256.Sum256(config))
	return &Project{Dir: dir, Lake: lake, Identity: identity}, nil
}

// Check invokes an independent Lean process with warnings treated as errors.
// It accepts trusted source only, limits captured diagnostics to 64 KiB, and
// removes the temporary input. A zero exit is not itself a domain proof:
// callers must construct the intended statement and enforce their axioms.
func (p Project) Check(ctx context.Context, source string, timeout time.Duration) ([]byte, error) {
	if timeout <= 0 {
		return nil, fmt.Errorf("lean: positive timeout required")
	}
	dir, err := os.MkdirTemp("", "math-proof-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "Proof.lean")
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		return nil, err
	}
	proofCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(proofCtx, p.Lake, "env", "lean", "-DwarningAsError=true", path)
	configureProjectProcess(cmd)
	cmd.Dir = p.Dir
	cmd.WaitDelay = time.Second
	var capture boundedLeanOutput
	cmd.Stdout, cmd.Stderr = &capture, &capture
	err = cmd.Run()
	if proofCtx.Err() != nil {
		return capture.buffer.Bytes(), proofCtx.Err()
	}
	return capture.buffer.Bytes(), err
}

// Bound diagnostic capture even when Mathlib returns many matches.
type boundedLeanOutput struct {
	buffer bytes.Buffer
}

func (b *boundedLeanOutput) Write(p []byte) (int, error) {
	const limit = 64 << 10
	if remaining := limit - b.buffer.Len(); remaining > 0 {
		_, _ = b.buffer.Write(p[:min(remaining, len(p))])
	}
	return len(p), nil
}
