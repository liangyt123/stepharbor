package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

func TestMeasure(t *testing.T) {
	f,err := parser.ParseFile(token.NewFileSet(),"x.go","package p; func f(a,b bool){ if a && b { for { break } } }",0)
	if err != nil {
		t.Fatal(err)
	}
	c,n := measure(f.Decls[0].(*ast.FuncDecl).Body)
	if c != 4 || n != 2 {
		t.Fatalf("complexity=%d nesting=%d",c,n)
	}
}

func TestRegressions(t *testing.T) {
	f := Finding{Rule:"complexity",Symbol:"p.f",File:"f.go",Value:16}
	old := Report{Findings:[]Finding{f}}
	f.Line = 10
	if got := regressions(Report{Findings:[]Finding{f}},old); len(got)!=0 {
		t.Fatal(got)
	}
	f.Value++
	if got := regressions(Report{Findings:[]Finding{f}},old); len(got)!=1 {
		t.Fatal(got)
	}
}

func TestGraphMetrics(t *testing.T) {
	p := map[string]*Package{"a":{},"b":{},"c":{}}
	graphMetrics(p,map[string]map[string]bool{"a":{"b":true},"b":{"c":true}})
	if p["a"].Depth!=2 || p["b"].FanIn!=1 || p["b"].FanOut!=1 {
		t.Fatal(p)
	}
}
