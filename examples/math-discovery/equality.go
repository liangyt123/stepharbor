package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"math/big"
	"strconv"
	"strings"
)

// A bounded public arithmetic expression, represented by data rather than Lean code.
type Equality struct {
	Domain, Left, Right, Path string
	Modulus                   int `json:",omitempty"`
}
type Witness struct {
	X, Y        int64
	Left, Right string
}

// Parse once into an audited syntax tree. The same tree is rendered and
// evaluated, preserving Nat's saturating subtraction.
func expression(text string) (ast.Expr, error) {
	if len(text) == 0 || len(text) > 200 {
		return nil, fmt.Errorf("invalid expression length")
	}
	for _, r := range text {
		if !strings.ContainsRune("xypow0123456789 +-*(),", r) {
			return nil, fmt.Errorf("invalid expression character")
		}
	}
	return parser.ParseExpr(text)
}
func walk(e ast.Expr, domain string, x, y int64, depth int, vars map[string]bool) (string, *big.Int, error) {
	fail := func() (string, *big.Int, error) { return "", nil, fmt.Errorf("unsupported or oversized expression") }
	if depth > 8 {
		return fail()
	}
	switch v := e.(type) {
	case *ast.ParenExpr:
		return walk(v.X, domain, x, y, depth+1, vars)
	case *ast.Ident:
		if v.Name == "x" || v.Name == "y" {
			vars[v.Name] = true
			n := x
			if v.Name == "y" {
				n = y
			}
			return v.Name, big.NewInt(n), nil
		}
	case *ast.BasicLit:
		n, err := strconv.ParseInt(v.Value, 10, 64)
		if v.Kind == token.INT && err == nil && n >= 0 && n <= 1000 {
			return fmt.Sprintf("(%d : %s)", n, domain), big.NewInt(n), nil
		}
	case *ast.BinaryExpr:
		l, a, err := walk(v.X, domain, x, y, depth+1, vars)
		if err != nil {
			return fail()
		}
		r, b, err := walk(v.Y, domain, x, y, depth+1, vars)
		if err != nil {
			return fail()
		}
		switch v.Op {
		case token.ADD:
			a.Add(a, b)
		case token.SUB:
			a.Sub(a, b)
			if domain == "Nat" && a.Sign() < 0 {
				a.SetInt64(0)
			}
		case token.MUL:
			a.Mul(a, b)
		default:
			return fail()
		}
		if a.BitLen() > 4096 {
			return fail()
		}
		return "(" + l + " " + v.Op.String() + " " + r + ")", a, nil
	case *ast.CallExpr:
		name, ok := v.Fun.(*ast.Ident)
		if !ok || name.Name != "pow" || len(v.Args) != 2 || v.Ellipsis.IsValid() {
			return fail()
		}
		exp, ok := v.Args[1].(*ast.BasicLit)
		if !ok || exp.Kind != token.INT {
			return fail()
		}
		n, err := strconv.ParseInt(exp.Value, 10, 64)
		if err != nil || n < 0 || n > 8 {
			return fail()
		}
		base, a, err := walk(v.Args[0], domain, x, y, depth+1, vars)
		if err != nil || int64(a.BitLen())*n > 4096 {
			return fail()
		}
		return fmt.Sprintf("(%s ^ %d)", base, n), a.Exp(a, big.NewInt(n), nil), nil
	}
	return fail()
}
func inspectEquality(e Equality) (string, *Witness, error) {
	domain := e.Domain
	switch e.Domain {
	case "Nat", "Int":
		if e.Modulus != 0 {
			return "", nil, fmt.Errorf("modulus requires ZMod")
		}
	case "ZMod":
		if e.Modulus < 2 || e.Modulus > 257 {
			return "", nil, fmt.Errorf("ZMod modulus must be 2..257")
		}
		domain = fmt.Sprintf("ZMod %d", e.Modulus)
	default:
		return "", nil, fmt.Errorf("invalid domain")
	}
	left, err := expression(e.Left)
	if err != nil {
		return "", nil, err
	}
	right, err := expression(e.Right)
	if err != nil {
		return "", nil, err
	}
	vars := map[string]bool{}
	l, _, err := walk(left, domain, 0, 0, 0, vars)
	if err != nil {
		return "", nil, err
	}
	r, _, err := walk(right, domain, 0, 0, 0, vars)
	if err != nil {
		return "", nil, err
	}
	var names []string
	for _, name := range []string{"x", "y"} {
		if vars[name] {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return "", nil, fmt.Errorf("no variables")
	}
	statement := "∀ " + strings.Join(names, " ") + " : " + domain + ", " + l + " = " + r
	values := []int64{0, 1, 2, 3, 5}
	if e.Domain == "Int" {
		values = append(values, -1, -2, -5)
	}
	for _, x := range values {
		for _, y := range values {
			_, a, ae := walk(left, domain, x, y, 0, vars)
			_, b, be := walk(right, domain, x, y, 0, vars)
			if ae != nil || be != nil {
				continue
			}
			if e.Domain == "ZMod" {
				m := big.NewInt(int64(e.Modulus))
				a.Mod(a, m)
				b.Mod(b, m)
			}
			if a.Cmp(b) != 0 {
				if e.Domain == "ZMod" {
					m := int64(e.Modulus)
					return statement, &Witness{x % m, y % m, a.String(), b.String()}, nil
				}
				return statement, &Witness{x, y, a.String(), b.String()}, nil
			}
		}
	}
	return statement, nil, nil
}
func equalityKey(e Equality) string {
	a, _, _ := inspectEquality(e)
	e.Left, e.Right = e.Right, e.Left
	b, _, _ := inspectEquality(e)
	return min(a, b)
}
