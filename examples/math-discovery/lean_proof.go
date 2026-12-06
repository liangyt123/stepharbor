package main

import (
	"bytes"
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
	Status           string
	Source           string
	SourceSHA256     string
	Diagnostic       string
	RemainingGoals   []string
	Premises         []string
	Backend          string
	Search           *ProofAttempt
	StateDisplayHash string
	Counterexample   *ArithmeticCounterexample
}

// ProofAttempt preserves the actual search input and outcome separately
// from a successful deterministic fallback.
type ProofAttempt struct {
	Status       string
	Source       string
	SourceSHA256 string
	Diagnostic   string
}

type leanProver struct {
	project  string
	lake     string
	identity string
	search   bool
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

// enableSearch requires the separate prepared project with the pinned
// upstream dependency. The dependency manifest already participates in identity.
func (p *leanProver) enableSearch() error {
	config, err := os.ReadFile(filepath.Join(p.project, "lakefile.toml"))
	if err != nil {
		return err
	}
	if !strings.Contains(string(config), "name = \"LeanCopilot\"") {
		return fmt.Errorf("lean-search requires the LeanCopilot project")
	}
	p.search = true
	p.identity += "/copilot-search-v1"
	return nil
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

// searchSource preserves the exact theorem statement. Only the fixed tactic
// changes; no external model output is interpolated into the source.
func searchSource(source string) string {
	header, _, _ := strings.Cut(source, " := by\n")
	return "import LeanCopilot\n" + header + " := by\n  search_proof\n"
}

func (p *leanProver) check(ctx context.Context, c Candidate) FormalProof {
	source, verdict, err := leanSource(c)
	if err != nil {
		return FormalProof{Status: "error", Diagnostic: err.Error()}
	}
	var attempt *ProofAttempt
	if p.search {
		r := p.runProof(ctx, searchSource(source), verdict, "LeanCopilot/ReProver", 30*time.Second)
		if r.Status == verdict {
			return r
		}
		attempt = &ProofAttempt{Status: r.Status, Source: r.Source, SourceSHA256: r.SourceSHA256, Diagnostic: r.Diagnostic}
	}
	r := p.runProof(ctx, source, verdict, "Mathlib", 20*time.Second)
	r.Search = attempt
	return r
}

func (p *leanProver) runProof(ctx context.Context, source, verdict, backend string, timeout time.Duration) FormalProof {
	result := FormalProof{Status: "error", Source: source, Backend: backend}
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
	proofCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(proofCtx, p.lake, "env", "lean", "-DwarningAsError=true", path)
	cmd.Dir = p.project
	var capture boundedLeanOutput
	cmd.Stdout, cmd.Stderr = &capture, &capture
	err = cmd.Run()
	output := capture.buffer.Bytes()
	if strings.Contains(source, "\n  find\n#print axioms research_goal") {
		result.Premises = parseLeanPremises(string(output))
	}
	if err != nil {
		if proofCtx.Err() != nil {
			result.Diagnostic = proofCtx.Err().Error()
		} else {
			result.Diagnostic = fmt.Sprintf("%v: %s", err, output[:min(len(output), 2048)])
			result.RemainingGoals = remainingLeanGoals(string(output))
			result.StateDisplayHash = leanStateDisplayHash(string(output))
		}
		return result
	}
	if proofCtx.Err() != nil {
		result.Diagnostic = proofCtx.Err().Error()
		return result
	}
	if strings.Contains(source, "#print axioms research_goal") {
		if err := checkResearchAxioms(string(output)); err != nil {
			result.Diagnostic = err.Error()
			return result
		}
	}
	result.Status = verdict
	return result
}

// The fixed source asks Lean to report every transitive axiom used by the
// theorem. Reject unknown axioms and fail closed if the receipt is missing.
func checkResearchAxioms(output string) error {
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "'research_goal' does not depend on any axioms" {
			return nil
		}
		const prefix = "'research_goal' depends on axioms: ["
		if !strings.HasPrefix(line, prefix) || !strings.HasSuffix(line, "]") {
			continue
		}
		for _, axiom := range strings.Split(strings.TrimSuffix(strings.TrimPrefix(line, prefix), "]"), ",") {
			switch strings.TrimSpace(axiom) {
			case "propext", "Classical.choice", "Quot.sound":
			default:
				return fmt.Errorf("unexpected proof axiom %q", axiom)
			}
		}
		return nil
	}
	return fmt.Errorf("missing Lean axiom receipt")
}

// Extract bounded display goals from Lean diagnostics. These are hints for
// the model, never executable propositions: local contexts can be essential.
func remainingLeanGoals(output string) []string {
	var goals []string
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "⊢") {
			continue
		}
		goal := []rune(strings.TrimSpace(strings.TrimPrefix(line, "⊢")))
		if len(goal) == 0 {
			continue
		}
		goals = append(goals, string(goal[:min(len(goal), 200)]))
		if len(goals) == 4 {
			break
		}
	}
	return goals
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
