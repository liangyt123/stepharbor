package lean

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseClosedGoal(t *testing.T) {
	raw := "Proof.lean:5:2: info: STEPHARBOR_GOAL {\"Statement\":\"∀ n : Nat, n = n\",\"LocalCount\":1}\nProof.lean:3:1: error: unsolved goals"
	g, err := parseClosedGoal(raw)
	if err != nil || g.LocalCount != 1 || g.Statement != "∀ n : Nat, n = n" {
		t.Fatalf("%+v %v", g, err)
	}
	if _, err := parseClosedGoal("STEPHARBOR_GOAL {\"Statement\":\"True\",\"LocalCount\":0}\n"); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"", raw + "\n" + raw, "info: STEPHARBOR_GOAL {}", "info: STEPHARBOR_GOAL {\"Statement\":\"P\",\"LocalCount\":17}", "info: STEPHARBOR_GOAL {\"Statement\":\"P\",\"LocalCount\":0} garbage"} {
		if _, err := parseClosedGoal(s); err == nil {
			t.Fatalf("accepted %q", s)
		}
	}
}

// Uses only the pinned Lean distribution, not the Mathlib download.
func TestNativeGoalProbe(t *testing.T) {
	if os.Getenv("STEPHARBOR_LEAN_NATIVE") != "1" {
		t.Skip("requires pinned Lean runtime")
	}
	dir := t.TempDir()
	for name, content := range map[string]string{"lean-toolchain": "leanprover/lean4:v4.24.0\n", "lakefile.toml": "name = \"fixture\"\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	p := Project{Dir: dir, Lake: "lake"}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	for _, tc := range []struct {
		body   string
		n      int
		needle string
	}{
		{"theorem root : ∀ n : Nat, n = n := by\n  intro n\n", 1, "∀"},
		{"theorem root : ∀ (P : Nat → Prop) (n : Nat), P n → P n := by\n  intro P n h\n", 3, "Prop"},
		{"theorem root : ∀ (α : Type) (x : α), x = x := by\n  intro α x\n", 2, "Type"},
	} {
		g, err := p.ProbeGoal(ctx, "import Lean\n", tc.body, 30*time.Second)
		if err != nil || g.LocalCount != tc.n || !strings.Contains(g.Statement, tc.needle) {
			t.Fatalf("native goal %+v: %+v %v", tc, g, err)
		}
		t.Log(g.Statement)
	}
	if _, err := p.ProbeGoal(ctx, "import Lean\n", "theorem root : True ∧ True := by\n  constructor\n", 30*time.Second); err == nil {
		t.Fatal("multiple goals accepted")
	}
}
