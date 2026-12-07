package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
)

// Proposition is data in a closed, typed mathematical language, not Lean
// source. Only fixed constructors are rendered; user variable names never
// appear in generated source. Lean remains the authority on proof status.
type Proposition struct {
	Expression string
	Modulus    int `json:",omitempty"`
}

type propositionTerm struct {
	text, domain string
}

type propositionCompiler struct {
	modulus        int
	next, nodes    int
	group, modular bool
	variables      map[string]propositionTerm
}

func compileProposition(p Proposition) (string, error) {
	if len(p.Expression) == 0 || len(p.Expression) > 3000 || p.Modulus < 0 || p.Modulus > 257 || p.Modulus == 1 {
		return "", fmt.Errorf("invalid proposition size or modulus")
	}
	for _, r := range p.Expression {
		if !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_(), ", r) {
			return "", fmt.Errorf("unsupported proposition character")
		}
	}
	expr, err := parser.ParseExpr(p.Expression)
	if err != nil {
		return "", fmt.Errorf("invalid proposition syntax")
	}
	c := propositionCompiler{modulus: p.Modulus, variables: map[string]propositionTerm{}}
	t, err := c.term(expr, 0)
	if err != nil {
		return "", err
	}
	if t.domain != "Prop" || c.modular != (p.Modulus != 0) {
		return "", fmt.Errorf("expected a proposition with a modulus only when using ZMod")
	}
	statement := t.text
	if c.group {
		statement = "∀ (A : Type) [AddCommGroup A], " + statement
	}
	if err := validateStatement(statement); err != nil {
		return "", fmt.Errorf("generated proposition exceeds accepted syntax or size")
	}
	return statement, nil
}

func (c *propositionCompiler) leanType(domain string) (string, error) {
	switch domain {
	case "Nat", "Int":
		return domain, nil
	case "ZMod":
		if c.modulus < 2 {
			return "", fmt.Errorf("ZMod requires Modulus 2..257")
		}
		c.modular = true
		return fmt.Sprintf("ZMod %d", c.modulus), nil
	case "Group":
		c.group = true
		return "A", nil
	default:
		return "", fmt.Errorf("unsupported mathematical domain")
	}
}

func (c *propositionCompiler) term(e ast.Expr, depth int) (propositionTerm, error) {
	fail := func(message string) (propositionTerm, error) {
		return propositionTerm{}, fmt.Errorf("%s", message)
	}
	c.nodes++
	if depth > 16 || c.nodes > 128 {
		return fail("proposition nesting or node budget exceeded")
	}
	if id, ok := e.(*ast.Ident); ok {
		if v, found := c.variables[id.Name]; found {
			return v, nil
		}
		return fail("unbound variable")
	}
	call, ok := e.(*ast.CallExpr)
	if !ok || call.Ellipsis.IsValid() {
		return fail("expected a variable or mathematical constructor")
	}
	id, ok := call.Fun.(*ast.Ident)
	if !ok {
		return fail("unsupported mathematical constructor")
	}
	op := id.Name
	if op == "forall" || op == "exists" {
		if len(call.Args) != 3 {
			return fail("quantifier requires variable, domain, body")
		}
		name, okName := call.Args[0].(*ast.Ident)
		domain, okDomain := call.Args[1].(*ast.Ident)
		if !okName || !okDomain || name.Name == "_" || len(name.Name) > 32 {
			return fail("invalid quantifier variable or domain")
		}
		if _, exists := c.variables[name.Name]; exists {
			return fail("duplicate bound variable")
		}
		typ, err := c.leanType(domain.Name)
		if err != nil {
			return propositionTerm{}, err
		}
		local := fmt.Sprintf("v%d", c.next)
		c.next++
		c.variables[name.Name] = propositionTerm{local, domain.Name}
		body, err := c.term(call.Args[2], depth+1)
		delete(c.variables, name.Name)
		if err != nil {
			return propositionTerm{}, err
		}
		if body.domain != "Prop" {
			return fail("quantifier body must be a proposition")
		}
		symbol := "∀"
		if op == "exists" {
			symbol = "∃"
		}
		return propositionTerm{"(" + symbol + " (" + local + " : " + typ + "), " + body.text + ")", "Prop"}, nil
	}
	switch op {
	case "nat", "int", "residue":
		if len(call.Args) != 1 {
			return fail("literal requires one nonnegative decimal integer")
		}
		lit, ok := call.Args[0].(*ast.BasicLit)
		if !ok || lit.Kind != token.INT {
			return fail("invalid integer literal")
		}
		n, err := strconv.Atoi(lit.Value)
		if err != nil || n < 0 || n > 1000 || strconv.Itoa(n) != lit.Value {
			return fail("integer literal must be decimal 0..1000")
		}
		domain := map[string]string{"nat": "Nat", "int": "Int", "residue": "ZMod"}[op]
		typ, err := c.leanType(domain)
		if err != nil {
			return propositionTerm{}, err
		}
		return propositionTerm{fmt.Sprintf("(%d : %s)", n, typ), domain}, nil
	case "zero":
		if len(call.Args) != 0 {
			return fail("zero takes no arguments")
		}
		c.group = true
		return propositionTerm{"(0 : A)", "Group"}, nil
	case "truth", "falsehood":
		if len(call.Args) != 0 {
			return fail("truth and falsehood take no arguments")
		}
		if op == "truth" {
			return propositionTerm{"True", "Prop"}, nil
		}
		return propositionTerm{"False", "Prop"}, nil
	}
	if len(call.Args) < 1 || len(call.Args) > 2 {
		return fail("constructor requires one or two arguments")
	}
	a, err := c.term(call.Args[0], depth+1)
	if err != nil {
		return propositionTerm{}, err
	}
	if op == "not" || op == "neg" {
		if len(call.Args) != 1 {
			return fail("unary constructor requires one argument")
		}
		if op == "not" && a.domain == "Prop" {
			return propositionTerm{"(¬ " + a.text + ")", "Prop"}, nil
		}
		if op == "neg" && (a.domain == "Int" || a.domain == "ZMod" || a.domain == "Group") {
			return propositionTerm{"(-" + a.text + ")", a.domain}, nil
		}
		return fail("invalid unary operand domain")
	}
	if len(call.Args) != 2 {
		return fail("binary constructor requires two arguments")
	}
	b, err := c.term(call.Args[1], depth+1)
	if err != nil {
		return propositionTerm{}, err
	}
	binary := func(symbol, domain string) (propositionTerm, error) {
		return propositionTerm{"(" + a.text + " " + symbol + " " + b.text + ")", domain}, nil
	}
	same := a.domain == b.domain
	numeric := a.domain == "Nat" || a.domain == "Int" || a.domain == "ZMod"
	ordered := a.domain == "Nat" || a.domain == "Int"
	switch op {
	case "eq", "ne":
		if same && a.domain != "Prop" {
			return binary(map[string]string{"eq": "=", "ne": "≠"}[op], "Prop")
		}
	case "lt", "le", "dvd":
		if same && ordered {
			return binary(map[string]string{"lt": "<", "le": "≤", "dvd": "∣"}[op], "Prop")
		}
	case "and", "or", "implies", "iff":
		if same && a.domain == "Prop" {
			return binary(map[string]string{"and": "∧", "or": "∨", "implies": "→", "iff": "↔"}[op], "Prop")
		}
	case "add", "sub":
		if same && (numeric || a.domain == "Group") {
			return binary(map[string]string{"add": "+", "sub": "-"}[op], a.domain)
		}
	case "mul":
		if same && numeric {
			return binary("*", a.domain)
		}
	case "div", "mod":
		if same && ordered {
			return binary(map[string]string{"div": "/", "mod": "%"}[op], a.domain)
		}
	case "pow":
		if numeric && b.domain == "Nat" {
			return binary("^", a.domain)
		}
	case "smul":
		if ordered && b.domain == "Group" {
			return binary("•", "Group")
		}
	case "gcd":
		if same && a.domain == "Nat" {
			return propositionTerm{"(Nat.gcd " + a.text + " " + b.text + ")", "Nat"}, nil
		}
	default:
		return fail("unknown mathematical constructor")
	}
	return fail("incompatible operand domains for constructor")
}

const propositionSchema = `{"type":"object","additionalProperties":false,"required":["Expression"],"properties":{"Expression":{"type":"string","maxLength":3000,"description":"Closed typed mathematical constructor expression; see PropositionGrammar in math-proof-catalog."},"Modulus":{"type":"integer","minimum":2,"maximum":257}}}`

func propositionGrammar() map[string]any {
	return map[string]any{
		"Domains":       []string{"Nat", "Int", "ZMod", "Group"},
		"Quantifiers":   "forall(name,Domain,body), exists(name,Domain,body); all variables must be bound",
		"Literals":      "nat(n), int(n), residue(n), zero() (abstract additive group), truth(), falsehood(); n=0..1000",
		"Relations":     "eq(a,b), ne(a,b), lt(a,b), le(a,b), dvd(a,b); order and divisibility only Nat/Int",
		"Logic":         "and(a,b), or(a,b), implies(a,b), iff(a,b), not(a)",
		"Arithmetic":    "add(a,b), sub(a,b), mul(a,b), neg(a), div(a,b), mod(a,b), pow(a,n), gcd(a,b); operands must have matching domains except Nat exponent",
		"Group":         "Group means an arbitrary AddCommGroup A; add, sub, neg, zero(), smul(n,p) with n Nat or Int",
		"Modulus":       "Supply Modulus 2..257 only if ZMod/residue is used; all residues share that modulus",
		"Limits":        "3000 expression bytes, 128 nodes, depth 16, no raw Lean, no free identifiers; type-correct compilation is not proof",
		"Example":       Proposition{Expression: "forall(p,Group,eq(add(p,zero()),p))"},
		"Conditional":   Proposition{Expression: "forall(p,Group,forall(k,Nat,implies(eq(smul(add(mul(nat(2),k),nat(1)),p),zero()),eq(smul(nat(2),smul(add(k,nat(1)),p)),p))))"},
		"FiniteExample": Proposition{Expression: "forall(x,ZMod,exists(y,ZMod,eq(mul(residue(2),y),x)))", Modulus: 7},
	}
}
