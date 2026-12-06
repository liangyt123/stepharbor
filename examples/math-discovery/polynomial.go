package main

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Polynomial uses ascending integer coefficients. Exact equality is independent of Lean.
type Polynomial struct{ Left, Right []int64 }
type PolynomialResult struct {
	Goal                   string
	Equal                  bool
	Degree, MismatchDegree int
	X, Left, Right         int64
}

var coverage = []string{"constant-identity", "constant-counterexample", "linear-identity", "linear-counterexample", "higher-identity", "higher-counterexample"}

func normalizePolynomial(a []int64) []int64 {
	for len(a) > 1 && a[len(a)-1] == 0 {
		a = a[:len(a)-1]
	}
	return a
}
func polynomialKey(p Polynomial) string {
	a, _ := json.Marshal(normalizePolynomial(p.Left))
	b, _ := json.Marshal(normalizePolynomial(p.Right))
	return min(string(a), string(b)) + "=" + max(string(a), string(b))
}
func polynomialValue(a []int64, x int64) int64 {
	var v int64
	for i := len(a) - 1; i >= 0; i-- {
		v = v*x + a[i]
	}
	return v
}
func inspectPolynomial(p Polynomial) (PolynomialResult, error) {
	for _, a := range [][]int64{p.Left, p.Right} {
		if len(a) < 1 || len(a) > 9 {
			return PolynomialResult{}, fmt.Errorf("invalid polynomial degree")
		}
		for _, v := range a {
			if v < -1000 || v > 1000 {
				return PolynomialResult{}, fmt.Errorf("coefficient outside bounds")
			}
		}
	}
	a, b := normalizePolynomial(p.Left), normalizePolynomial(p.Right)
	d := max(len(a), len(b)) - 1
	r := PolynomialResult{Degree: d, Equal: true, MismatchDegree: -1}
	for i := 0; i <= d; i++ {
		var l, v int64
		if i < len(a) {
			l = a[i]
		}
		if i < len(b) {
			v = b[i]
		}
		if l != v {
			r.Equal = false
			r.MismatchDegree = i
			break
		}
	}
	prefix := "constant"
	if d == 1 {
		prefix = "linear"
	} else if d > 1 {
		prefix = "higher"
	}
	r.Goal = prefix + "-identity"
	if !r.Equal {
		r.Goal = prefix + "-counterexample"
		for x := int64(0); x <= 8; x++ {
			l, v := polynomialValue(a, x), polynomialValue(b, x)
			if l != v {
				r.X, r.Left, r.Right = x, l, v
				return r, nil
			}
		}
		return r, fmt.Errorf("nonzero degree-8 polynomial lacks a witness")
	}
	return r, nil
}
func polynomialSource(p Polynomial) (string, error) {
	r, err := inspectPolynomial(p)
	if err != nil {
		return "", err
	}
	render := func(a []int64) string {
		terms := make([]string, len(a))
		for i, v := range a {
			terms[i] = fmt.Sprintf("(%d : ℤ) * x ^ %d", v, i)
		}
		return strings.Join(terms, " + ")
	}
	stmt := "∀ x : ℤ, " + render(p.Left) + " = " + render(p.Right)
	tactic := "intro x\n  ring"
	if !r.Equal {
		stmt = "¬ (" + stmt + ")"
		tactic = fmt.Sprintf("intro h\n  have hx := h (%d : ℤ)\n  norm_num at hx", r.X)
	}
	return header + declaration("research_goal", stmt, tactic) + strings.TrimPrefix(footer, "\n"), nil
}
func polynomialFixture(goal string, round int) Polynomial {
	a := []int64{int64(round + 1)}
	if strings.HasPrefix(goal, "linear") {
		a = append(a, 1)
	} else if strings.HasPrefix(goal, "higher") {
		a = append(a, 0, 1)
	}
	b := append([]int64(nil), a...)
	if strings.HasSuffix(goal, "counterexample") {
		b[0]++
	} else {
		b = append(b, 0)
	}
	return Polynomial{a, b}
}
