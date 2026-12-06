package main

import (
	"strings"
	"testing"
)

func TestPolynomialExactEvidence(t *testing.T) {
	for _, g := range coverage {
		p := polynomialFixture(g, 0)
		r, err := inspectPolynomial(p)
		if err != nil || r.Goal != g {
			t.Fatalf("%s: %+v %v", g, r, err)
		}
		if !r.Equal && r.Left == r.Right {
			t.Fatal("invalid witness")
		}
	}
	p := Polynomial{[]int64{0, -1, 1}, []int64{0}}
	r, err := inspectPolynomial(p)
	if err != nil || r.Equal || r.X != 2 || r.Left != 2 || r.Right != 0 || r.MismatchDegree != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	if polynomialKey(Polynomial{[]int64{1, 0}, []int64{2}}) != polynomialKey(Polynomial{[]int64{2, 0}, []int64{1}}) {
		t.Fatal("normalization mismatch")
	}
	src, err := polynomialSource(p)
	if err != nil || !strings.Contains(src, "h (2 : ℤ)") || !strings.Contains(src, "#print axioms research_goal") {
		t.Fatalf("%s %v", src, err)
	}
	for _, p := range []Polynomial{{nil, []int64{1}}, {[]int64{1001}, []int64{0}}, {make([]int64, 10), []int64{0}}} {
		if _, err := inspectPolynomial(p); err == nil {
			t.Fatal("invalid polynomial accepted")
		}
	}
}
