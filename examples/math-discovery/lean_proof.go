package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// FormalProof is distinct from the exact Go comparison. Only a successful
// Lean process can produce proved/refuted.
type FormalProof struct {
	Status       string
	Source       string
	SourceSHA256 string
	Diagnostic   string
}

type leanProver struct {
	project  string
	lake     string
	identity string
}

func openLeanProver(project string) (*leanProver, error) {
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
	return &leanProver{project: dir, lake: lake, identity: identity}, nil
}

// Polynomial source is generated solely from validated, bounded integers.
func leanPolynomial(a []int64) string {
	terms := make([]string, len(a))
	for i, c := range a {
		terms[i] = fmt.Sprintf("(%d : Int) * x ^ %d", c, i)
	}
	return "(" + strings.Join(terms, " + ") + ")"
}

// Degree <= 8 and |x| <= 8 keep Horner evaluation well within int64.
func polynomialAt(a []int64, x int64) int64 {
	var y int64
	for i := len(a) - 1; i >= 0; i-- {
		y = y*x + a[i]
	}
	return y
}

func leanSource(c Candidate) (source, verdict string, err error) {
	equal, valid := verify(c)
	if !valid {
		return "", "", fmt.Errorf("invalid polynomial comparison")
	}
	left, right := leanPolynomial(c.Left), leanPolynomial(c.Right)
	header := "import Mathlib.Tactic.Ring\nimport Mathlib.Tactic.NormNum\n\n"
	if equal {
		return header + fmt.Sprintf("theorem verified_identity (x : Int) : %s = %s := by\n  ring\n", left, right), "proved", nil
	}
	for x := int64(0); x <= 8; x++ {
		if polynomialAt(c.Left, x) != polynomialAt(c.Right, x) {
			return header + fmt.Sprintf("theorem verified_counterexample : Not (forall x : Int, %s = %s) := by\n  intro h\n  have hw := h (%d : Int)\n  norm_num at hw\n", left, right, x), "refuted", nil
		}
	}
	return "", "", fmt.Errorf("no counterexample found")
}

func (p *leanProver) check(ctx context.Context, c Candidate) FormalProof {
	source, verdict, err := leanSource(c)
	result := FormalProof{Status: "error", Source: source}
	if err != nil {
		result.Diagnostic = err.Error()
		return result
	}
	result.SourceSHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(source)))
	// The temporary file name and process arguments are not model-controlled.
	dir, err := os.MkdirTemp("", "math-proof-")
	if err != nil {
		result.Diagnostic = err.Error()
		return result
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "Proof.lean")
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		result.Diagnostic = err.Error()
		return result
	}
	proofCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(proofCtx, p.lake, "env", "lean", path)
	cmd.Dir = p.project
	output, err := cmd.CombinedOutput()
	if err != nil {
		if proofCtx.Err() != nil {
			result.Diagnostic = proofCtx.Err().Error()
		} else {
			result.Diagnostic = fmt.Sprintf("%v: %s", err, output[:min(len(output), 2048)])
		}
		return result
	}
	if proofCtx.Err() != nil {
		result.Diagnostic = proofCtx.Err().Error()
		return result
	}
	result.Status = verdict
	return result
}
