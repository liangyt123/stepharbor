package main

import (
	"strings"
	"testing"
)

func TestPropositionCompiler(t *testing.T) {
	for _, tc := range []struct {
		p    Proposition
		want string
	}{
		{Proposition{Expression: "forall(p,Group,eq(add(p,zero()),p))"}, "∀ (A : Type) [AddCommGroup A], (∀ (v0 : A), ((v0 + (0 : A)) = v0))"},
		{Proposition{Expression: "forall(x,ZMod,exists(y,ZMod,eq(mul(residue(2),y),x)))", Modulus: 7}, "∃ (v1 : ZMod 7)"},
		{Proposition{Expression: "forall(n,Nat,implies(eq(mod(n,nat(2)),nat(1)),ne(n,nat(0))))"}, "→"},
		{Proposition{Expression: "forall(p,Group,forall(k,Nat,eq(smul(k,p),smul(k,p))))"}, "•"},
	} {
		got, err := compileProposition(tc.p)
		if err != nil || !strings.Contains(got, tc.want) {
			t.Fatalf("got %q err=%v want %q", got, err, tc.want)
		}
		if _, err := source(Candidate{Statement: got, Path: "intros/simp"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []Proposition{
		{Expression: "eq(x,x)"},
		{Expression: "forall(x,Nat,eq(x,int(1)))"},
		{Expression: "forall(x,ZMod,eq(x,x))"},
		{Expression: "truth()", Modulus: 7},
		{Expression: "forall(x,Nat,forall(x,Nat,eq(x,x)))"},
		{Expression: "forall(x,Nat,x)"},
		{Expression: "eq(nat(01),nat(1))"},
		{Expression: "Lean.run_tac()"},
		{Expression: "truth() -- sorry"},
		{Expression: strings.Repeat("not(", 20) + "truth()" + strings.Repeat(")", 20)},
	} {
		if _, err := compileProposition(p); err == nil {
			t.Fatalf("accepted invalid proposition: %+v", p)
		}
	}
}

func TestPropositionExamples(t *testing.T) {
	for _, key := range []string{"Example", "Conditional", "FiniteExample"} {
		p := propositionGrammar()[key].(Proposition)
		if _, err := compileProposition(p); err != nil {
			t.Fatalf("%s: %v", key, err)
		}
	}
}
