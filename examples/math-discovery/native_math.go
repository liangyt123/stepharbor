package main

import (
	"context"
	"fmt"
	"os"

	"github.com/liangyt123/stepharbor/plugins/lean"
	"github.com/liangyt123/stepharbor/src/service"
)

// The agent can use native propositions only with an explicitly configured
// isolated backend. The result cannot enter the trusted proof/memory path.
func (t mathTools) nativeInput(statement *string, op, recipe string) (lean.NativeInput, error) {
	if t.native == nil {
		return lean.NativeInput{}, service.InputError("isolated native Lean not configured on the server")
	}
	in := lean.NativeInput{Statement: *statement, Operation: op, Recipe: recipe}
	if err := in.Validate(); err != nil {
		return lean.NativeInput{}, service.InputError(err.Error())
	}
	return in, nil
}

func (t mathTools) nativeProof(p MathProofInput, op string) (lean.NativeInput, error) {
	if p.Equality != nil || p.Goal != "" || p.LocalGoal {
		return lean.NativeInput{}, service.InputError("Proposition is exclusive of Equality, Goal and LocalGoal")
	}
	return t.nativeInput(p.Proposition, op, p.Path)
}

func (t mathTools) runNative(ctx context.Context, in lean.NativeInput) (lean.NativeResult, error) {
	ctx = t.config.parallelContext(ctx)
	return resourceCall(ctx, "lean", func() (lean.NativeResult, error) { return t.native(ctx, in) })
}

func (t mathTools) validateFormalize(in MathFormalizeInput) error {
	if in.Proposition == nil {
		_, err := formalizeEquality(in.Equality)
		return err
	}
	if in.Equality != (Equality{}) {
		return service.InputError("choose either flat Equality fields or Proposition")
	}
	_, err := t.nativeInput(in.Proposition, "formalize", "")
	return err
}

func (t mathTools) formalize(ctx context.Context, in MathFormalizeInput) (map[string]any, error) {
	if in.Proposition == nil {
		return formalizeEquality(in.Equality)
	}
	if err := t.validateFormalize(in); err != nil {
		return nil, err
	}
	r, err := t.runNative(ctx, lean.NativeInput{Statement: *in.Proposition, Operation: "formalize"})
	if err != nil {
		return nil, err
	}
	return map[string]any{"Statement": r.Statement, "InputSHA256": r.InputSHA256, "ProofStatus": "unverified", "Native": r}, nil
}

func (t *mathTools) openNative(ctx context.Context) (string, error) {
	image := os.Getenv("STEPHARBOR_NATIVE_LEAN_IMAGE")
	if image == "" {
		return "", nil
	}
	n, err := lean.OpenNative(image)
	if err != nil {
		return "", err
	}
	// Actual backend readiness, not just schema registration. Any failure
	// blocks startup; never fall back to a trusted host check.
	for _, in := range []lean.NativeInput{
		{Statement: "∀ n : ℕ, n + 0 = n", Operation: "formalize"},
		{Statement: "∀ (G : Type) [AddCommGroup G] (H : AddSubgroup G), (0 : G) ∈ H", Operation: "prove", Recipe: "simp"},
		{Statement: "(1 : ℕ) = 0", Operation: "refute", Recipe: "decide"},
	} {
		result, err := n.Run(ctx, in)
		if err != nil {
			return "", fmt.Errorf("native Lean preflight: %w", err)
		}
		if in.Operation == "formalize" && result.Status != "advisory" || in.Operation != "formalize" && result.ReplayStatus != "matched" {
			return "", fmt.Errorf("native Lean preflight did not establish expected evidence")
		}
	}
	t.native = n.Run
	return n.Identity, nil
}
