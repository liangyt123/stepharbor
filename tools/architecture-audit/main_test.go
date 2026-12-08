package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMeasure(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "x.go",
		"package p; func f(a,b bool){ if a && b { for { break } } }", 0)
	if err != nil {
		t.Fatal(err)
	}
	complexity, nesting := measure(f.Decls[0].(*ast.FuncDecl).Body)
	if complexity != 4 || nesting != 2 {
		t.Fatalf("complexity=%d nesting=%d", complexity, nesting)
	}
}

func TestMeasureExcludesNestedFunctionLiterals(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "x.go", `package p
func outer() {
	if true {
		_ = func() {
			if true {
				for {
					break
				}
			}
		}
	}
}`, 0)
	if err != nil {
		t.Fatal(err)
	}
	outer := f.Decls[0].(*ast.FuncDecl)
	complexity, nesting := measure(outer.Body)
	if complexity != 2 || nesting != 1 {
		t.Fatalf("outer complexity=%d nesting=%d", complexity, nesting)
	}

	var inner *ast.FuncLit
	ast.Inspect(outer.Body, func(node ast.Node) bool {
		if literal, ok := node.(*ast.FuncLit); ok {
			inner = literal
			return false
		}
		return true
	})
	if inner == nil {
		t.Fatal("nested function literal not found")
	}
	complexity, nesting = measure(inner.Body)
	if complexity != 3 || nesting != 2 {
		t.Fatalf("closure complexity=%d nesting=%d", complexity, nesting)
	}
}

func TestMeasureNil(t *testing.T) {
	complexity, nesting := measure(nil)
	if complexity != 1 || nesting != 0 {
		t.Fatalf("complexity=%d nesting=%d", complexity, nesting)
	}
}

func TestRegressions(t *testing.T) {
	finding := Finding{Rule: "complexity", Symbol: "p.f", File: "f.go", Value: 16}
	baseline := Report{Findings: []Finding{finding}}
	finding.Line = 10
	if got := regressions(Report{Findings: []Finding{finding}}, baseline); len(got) != 0 {
		t.Fatal(got)
	}
	finding.Value++
	if got := regressions(Report{Findings: []Finding{finding}}, baseline); len(got) != 1 {
		t.Fatal(got)
	}
}

func TestRegressionsPreserveMultiplicityAndHardness(t *testing.T) {
	finding := Finding{Rule: "complexity", Symbol: "p.f", File: "f.go", Value: 20}
	second := finding
	second.Line = 20
	second.Value = 16
	baseline := Report{Findings: []Finding{finding}}
	if got := regressions(Report{Findings: []Finding{finding, second}}, baseline); len(got) != 1 || got[0] != second {
		t.Fatalf("additional finding was hidden: %+v", got)
	}
	hard := finding
	hard.Hard = true
	if got := regressions(Report{Findings: []Finding{hard}}, baseline); len(got) != 1 || !got[0].Hard {
		t.Fatalf("hard finding was hidden by a warning: %+v", got)
	}
}

func TestBoundaryRegressionEvidence(t *testing.T) {
	base, root := t.TempDir(), t.TempDir()
	for _, dir := range []string{base, root} {
		writeFixture(t, dir, "go.mod", "module example.com/auditfixture\n")
		writeFixture(t, dir, "plugins/p/p.go", "package p\n")
		writeFixture(t, dir, "src/core/core.go", "package core\n")
	}
	writeFixture(t, root, "src/core/core.go", "package core\nimport _ \"example.com/auditfixture/plugins/p\"\n")
	limits := Limits{Complexity: 15, Lines: 100, Nesting: 4}
	old, err := scan(base, limits, true, false)
	if err != nil {
		t.Fatal(err)
	}
	current, err := scan(root, limits, true, true)
	if err != nil {
		t.Fatal(err)
	}
	got := regressions(current, old)
	if len(got) != 1 || !got[0].Hard || got[0].Rule != "core-plugin" || got[0].File != "src/core/core.go" || got[0].Line != 2 {
		t.Fatalf("unexpected boundary evidence: %+v", got)
	}
	if got := regressions(current, current); len(got) != 0 {
		t.Fatalf("unchanged baseline failed: %+v", got)
	}
}

func TestGraphMetricsDAG(t *testing.T) {
	packages := map[string]*Package{"a": {}, "b": {}, "c": {}, "d": {}}
	imports := map[string]map[string]bool{
		"a": {"b": true, "c": true},
		"b": {"d": true},
		"c": {"d": true},
	}
	components, cycles := graphMetrics(packages, imports, nil)
	if len(components) != 4 || len(cycles) != 0 {
		t.Fatalf("components=%v cycles=%v", components, cycles)
	}
	if packages["a"].Depth != 2 || packages["b"].Depth != 1 ||
		packages["c"].Depth != 1 || packages["d"].Depth != 0 {
		t.Fatalf("unexpected DAG depths: %#v", packages)
	}
	if packages["a"].FanOut != 2 || packages["d"].FanIn != 2 {
		t.Fatalf("unexpected coupling metrics: %#v", packages)
	}
}

func TestGraphMetricsSelfCycle(t *testing.T) {
	packages := map[string]*Package{"a": {}}
	components, cycles := graphMetrics(packages,
		map[string]map[string]bool{"a": {"a": true}},
		[]Edge{{From: "a", To: "a", File: "a.go", Line: 7}},
	)
	if len(components) != 1 || len(cycles) != 1 {
		t.Fatalf("components=%v cycles=%v", components, cycles)
	}
	if !packages["a"].Cyclic || packages["a"].Depth != 0 {
		t.Fatalf("unexpected package metrics: %#v", packages["a"])
	}
	if strings.Join(cycles[0].Path, " -> ") != "a -> a" {
		t.Fatalf("cycle path=%v", cycles[0].Path)
	}
	if len(cycles[0].Edges) != 1 || cycles[0].Edges[0].Line != 7 {
		t.Fatalf("cycle evidence=%v", cycles[0].Edges)
	}
}

func TestGraphMetricsMultiPackageCycleAndCondensedDepth(t *testing.T) {
	packages := map[string]*Package{"a": {}, "b": {}, "c": {}, "d": {}}
	imports := map[string]map[string]bool{
		"a": {"b": true},
		"b": {"a": true, "c": true},
		"c": {"d": true},
		"d": {},
	}
	edges := []Edge{
		{From: "a", To: "b", File: "a.go", Line: 3},
		{From: "b", To: "a", File: "b.go", Line: 4},
	}
	components, cycles := graphMetrics(packages, imports, edges)
	if len(components) != 3 || len(cycles) != 1 {
		t.Fatalf("components=%v cycles=%v", components, cycles)
	}
	if strings.Join(cycles[0].Path, " -> ") != "a -> b -> a" {
		t.Fatalf("cycle path=%v", cycles[0].Path)
	}
	if packages["a"].Component != packages["b"].Component ||
		packages["a"].Depth != 2 || packages["b"].Depth != 2 ||
		packages["c"].Depth != 1 || packages["d"].Depth != 0 {
		t.Fatalf("unexpected condensed depths: %#v", packages)
	}
}

func TestGraphMetricsEmpty(t *testing.T) {
	components, cycles := graphMetrics(map[string]*Package{}, map[string]map[string]bool{}, nil)
	if len(components) != 0 || len(cycles) != 0 {
		t.Fatalf("components=%v cycles=%v", components, cycles)
	}
}

func TestFunctionGraphCallsAndCandidates(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "go.mod", "module example.com/auditfixture\n\ngo 1.23.0\n")
	writeFixture(t, root, "main.go", "package audit\n\n"+
		"import \"example.com/auditfixture/helper\"\n\n"+
		"type Runner interface { Run() }\n"+
		"type worker struct{}\n"+
		"func (worker) Run() { helperFunc() }\n"+
		"func helperFunc() {}\n"+
		"func recurse(n int) { if n > 0 { recurse(n - 1) } }\n"+
		"func invoke(r Runner, w worker) { r.Run(); w.Run(); helper.Do() }\n")
	writeFixture(t, root, "helper/helper.go", "package helper\n\nfunc Do() {}\n")

	graph, err := scanFunctionGraph(root, "example.com/auditfixture")
	if err != nil {
		t.Fatal(err)
	}

	hasRecursiveCall := false
	hasQualifiedCall := false
	for _, call := range graph.Calls {
		if call.From == "example.com/auditfixture.recurse" &&
			call.To == "example.com/auditfixture.recurse" {
			hasRecursiveCall = true
		}
		if call.From == "example.com/auditfixture.invoke" &&
			call.To == "example.com/auditfixture/helper.Do" {
			hasQualifiedCall = true
		}
	}
	if !hasRecursiveCall {
		t.Fatal("recursive function call was not resolved")
	}
	if !hasQualifiedCall {
		t.Fatal("qualified internal package call was not resolved")
	}

	hasContract := false
	hasConcreteMethod := false
	hasInterfaceNode := false
	for _, call := range graph.Calls {
		if call.From == "example.com/auditfixture.invoke" && call.To == "example.com/auditfixture.worker.Run" {
			hasConcreteMethod = true
		}
	}
	for _, candidate := range graph.Candidates {
		if candidate.From == "example.com/auditfixture.invoke" &&
			candidate.To == "example.com/auditfixture.Runner.Run" {
			hasContract = true
		}
	}
	for _, function := range graph.Functions {
		if function.ID == "example.com/auditfixture.Runner.Run" &&
			function.Kind == "interface-method" {
			hasInterfaceNode = true
		}
	}
	if !hasContract || !hasConcreteMethod || !hasInterfaceNode {
		t.Fatalf("contract=%v concrete method=%v interface node=%v graph=%#v",
			hasContract, hasConcreteMethod, hasInterfaceNode, graph)
	}
	if graph.Stats.CandidateCalls == 0 || graph.Stats.ResolvedCalls == 0 {
		t.Fatalf("unexpected function graph stats: %#v", graph.Stats)
	}
}

func TestFunctionGraphRespectsLexicalScopes(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "go.mod", "module example.com/auditfixture\n\ngo 1.23.0\n")
	writeFixture(t, root, "main.go", `package audit

import helper "example.com/auditfixture/helper"

func target() func() { return func() {} }

func invoke() {
	target()
	{
		target := func() {}
		target()
		_ = func() { target() }
	}
	target()
	if target := target(); target != nil {
		target()
	}
	target()
	_ = func() { target() }

	helper.Do()
	{
		helper := struct{ Do func() }{Do: func() {}}
		helper.Do()
	}
	helper.Do()
}
`)
	writeFixture(t, root, "helper/helper.go", "package helper\n\nfunc Do() {}\n")

	graph, err := scanFunctionGraph(root, "example.com/auditfixture")
	if err != nil {
		t.Fatal(err)
	}

	const invokeID = "example.com/auditfixture.invoke"
	const targetID = "example.com/auditfixture.target"
	const helperID = "example.com/auditfixture/helper.Do"
	directTargets, closureTargets, packageCalls := 0, 0, 0
	for _, call := range graph.Calls {
		if call.To == targetID {
			if call.From == invokeID {
				directTargets++
			} else if strings.Contains(call.From, ".<func-literal#") {
				closureTargets++
			}
		}
		if call.From == invokeID && call.To == helperID {
			packageCalls++
		}
	}
	if directTargets != 4 || closureTargets != 1 || packageCalls != 2 {
		t.Fatalf("resolved calls: direct=%d closure=%d package=%d", directTargets, closureTargets, packageCalls)
	}

	shadowed := map[string]int{}
	for _, call := range graph.Unresolved {
		if call.Reason == "indirect function value" {
			shadowed[call.From]++
		}
	}
	if shadowed[invokeID] != 3 {
		t.Fatalf("direct shadowed calls=%d, want 3: %#v", shadowed[invokeID], shadowed)
	}
	total := 0
	for _, count := range shadowed {
		total += count
	}
	if total != 4 {
		t.Fatalf("shadowed calls=%d, want 4: %#v", total, shadowed)
	}
}

func TestAuditClosureMetricsAndInitIdentity(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "go.mod", "module example.com/auditfixture\n")
	writeFixture(t, root, "a.go", "package audit\nfunc init() {}\nfunc init() {}\nfunc run() { _ = func() { if true { for { break } } } }\n")
	writeFixture(t, root, "b.go", "package audit\nfunc init() {}\n")
	report, err := scan(root, Limits{Complexity: 2, Lines: 100, Nesting: 10}, false, true)
	if err != nil {
		t.Fatal(err)
	}
	initCount, closureCount := 0, 0
	for _, node := range report.FunctionGraph.Functions {
		if node.Kind == "init" {
			initCount++
		}
		if node.Kind == "closure" {
			for _, finding := range report.Findings {
				if finding.Symbol == node.ID && finding.Rule == "complexity" && finding.Value == 3 {
					closureCount++
				}
			}
		}
	}
	if initCount != 3 || closureCount != 1 {
		t.Fatalf("init nodes=%d closure findings=%d", initCount, closureCount)
	}
}

func TestAuditUnclassifiedCallsAreNotSilent(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "go.mod", "module example.com/auditfixture\n")
	writeFixture(t, root, "a.go", "package audit\nfunc factory() func() { return func() {} }\nfunc run(v struct{ Fn func() }) { v.Fn(); factory()(); func() {}(); _ = len(\"x\") }\n")
	graph, err := scanFunctionGraph(root, "example.com/auditfixture")
	if err != nil {
		t.Fatal(err)
	}
	if graph.Stats.ResolvedCalls != 2 || graph.Stats.UnresolvedCalls != 2 || graph.Stats.BuiltinCalls != 1 {
		t.Fatalf("unexpected call accounting: %+v", graph.Stats)
	}
}

func TestFunctionGraphEmpty(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "go.mod", "module example.com/empty\n\ngo 1.23.0\n")
	graph, err := scanFunctionGraph(root, "example.com/empty")
	if err != nil {
		t.Fatal(err)
	}
	if len(graph.Functions) != 0 || len(graph.Calls) != 0 ||
		len(graph.Candidates) != 0 || len(graph.Unresolved) != 0 {
		t.Fatalf("expected empty graph, got %#v", graph)
	}
}

func writeFixture(t *testing.T, root, name, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}
