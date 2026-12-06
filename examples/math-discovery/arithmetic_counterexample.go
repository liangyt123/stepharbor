package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"math/big"
	"strconv"
)

type ArithmeticCounterexample struct {
	X     int64
	Y     int64
	Left  string
	Right string
}

// Evaluate precisely the same restricted AST as auxiliaryExpr. Nat
// subtraction saturates at zero; Int subtraction is signed. Bound bit
// lengths before exponentiation to keep adversarial proposals cheap.
func evalArithmetic(e ast.Expr, domain string, x, y int64) (*big.Int, bool) {
	bounded := func(v *big.Int) (*big.Int, bool) {
		return v, v.BitLen() <= 4096
	}
	switch v := e.(type) {
	case *ast.ParenExpr:
		return evalArithmetic(v.X, domain, x, y)
	case *ast.Ident:
		if v.Name == "x" {
			return big.NewInt(x), true
		}
		if v.Name == "y" {
			return big.NewInt(y), true
		}
	case *ast.BasicLit:
		n, err := strconv.ParseInt(v.Value, 10, 64)
		if v.Kind == token.INT && err == nil && n >= 0 && n <= 1000 {
			return big.NewInt(n), true
		}
	case *ast.BinaryExpr:
		a, ok := evalArithmetic(v.X, domain, x, y)
		b, valid := evalArithmetic(v.Y, domain, x, y)
		if !ok || !valid {
			break
		}
		switch v.Op {
		case token.ADD:
			return bounded(a.Add(a, b))
		case token.SUB:
			a.Sub(a, b)
			if domain == "Nat" && a.Sign() < 0 {
				a.SetInt64(0)
			}
			return bounded(a)
		case token.MUL:
			return bounded(a.Mul(a, b))
		}
	case *ast.CallExpr:
		name, ok := v.Fun.(*ast.Ident)
		if !ok || name.Name != "pow" || len(v.Args) != 2 {
			break
		}
		exp, ok := v.Args[1].(*ast.BasicLit)
		if !ok {
			break
		}
		n, err := strconv.ParseInt(exp.Value, 10, 64)
		base, valid := evalArithmetic(v.Args[0], domain, x, y)
		if err != nil || n < 0 || n > 8 || !valid || int64(base.BitLen())*n > 4096 {
			break
		}
		return bounded(base.Exp(base, big.NewInt(n), nil))
	}
	return nil, false
}

func findArithmeticCounterexample(p AuxiliaryProposal) *ArithmeticCounterexample {
	if _, err := auxiliaryStatement(p); err != nil {
		return nil
	}
	left, err := parser.ParseExpr(p.Left)
	if err != nil {
		return nil
	}
	right, err := parser.ParseExpr(p.Right)
	if err != nil {
		return nil
	}
	values := []int64{0, 1, 2, 3, 5}
	if p.Domain == "Int" {
		values = append(values, -1, -2, -5)
	}
	for _, x := range values {
		for _, y := range values {
			a, ok := evalArithmetic(left, p.Domain, x, y)
			b, valid := evalArithmetic(right, p.Domain, x, y)
			if ok && valid && a.Cmp(b) != 0 {
				return &ArithmeticCounterexample{X: x, Y: y, Left: a.String(), Right: b.String()}
			}
		}
	}
	return nil
}

func counterexampleReceipt(source string, witness *ArithmeticCounterexample) FormalProof {
	return FormalProof{Status: "error", Source: source, SourceSHA256: sourceDigest(source), Backend: "counterexample", Diagnostic: "exact arithmetic counterexample; Lean not executed", Counterexample: witness}
}
