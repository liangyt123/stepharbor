package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestTypedGraphAccuracy(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "go.mod", "module example.com/auditfixture\n\ngo 1.23.0\n")
	writeFixture(t, root, "a.go", `package audit
type Runner interface { Run() }
type Embedded struct { Runner }
type Box[T any] struct{}
func (Box[T]) Run() {}
type Unrelated struct{}
func (Unrelated) Run(n int) {}
func Generic[T any](v T) T { return v }
func use(r Runner, e Embedded, b Box[int], fn func(), fns []func(), m map[int]func()) {
	Generic[int](1)
	Generic("x")
	b.Run()
	Box[int].Run(b)
	r.Run()
	e.Run()
	fn()
	fns[0]()
	m[0]()
	(func(){})()
	_ = int(1)
	_ = len(fns)
}
func constrained[T Runner](r T) { r.Run() }
`)
	graph, err := scanFunctionGraph(root, "example.com/auditfixture")
	if err != nil {
		t.Fatal(err)
	}
	const p = "example.com/auditfixture."
	want := map[string]int{}
	want[p+"use|"+p+"Generic"] = 2
	want[p+"use|"+p+"Box.Run"] = 2
	want[p+"use|"+p+"use.<func-literal#1@a.go>"] = 1
	got := map[string]int{}
	for _, edge := range graph.Calls {
		got[edge.From+"|"+edge.To]++
	}
	tp, fp, fn := 0, 0, 0
	for edge, count := range got {
		tp += min(count, want[edge])
		fp += max(0, count-want[edge])
	}
	for edge, count := range want {
		fn += max(0, count-got[edge])
	}
	t.Logf("static edge oracle: TP=%d FP=%d FN=%d", tp, fp, fn)
	if tp != 5 || fp != 0 || fn != 0 {
		t.Fatalf("static edge accuracy: got=%v want=%v", got, want)
	}
	dynamic, indirect := 0, 0
	for _, call := range graph.Unresolved {
		switch call.Reason {
		case "dynamic interface dispatch":
			dynamic++
			if len(call.Candidates) != 1 || call.Candidates[0] != p+"Runner.Run" {
				t.Fatalf("incorrect interface contract: %+v", call)
			}
		case "indirect function value":
			indirect++
		default:
			t.Fatalf("unexpected unresolved call: %+v", call)
		}
	}
	if dynamic != 3 || indirect != 3 || graph.Stats.Conversions != 1 ||
		graph.Stats.BuiltinCalls != 1 || graph.Stats.TotalSites != 13 {
		t.Fatalf("incorrect call partition: dynamic=%d indirect=%d stats=%+v", dynamic, indirect, graph.Stats)
	}
}

func TestBuildProfilesDoNotUnionEdges(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "go.mod", "module example.com/auditfixture\n\ngo 1.23.0\n")
	writeFixture(t, root, "a/a.go", "package a\n")
	writeFixture(t, root, "b/b.go", "package b\n")
	writeFixture(t, root, "a/platform_linux.go", "package a\nimport _ \"example.com/auditfixture/b\"\n")
	writeFixture(t, root, "b/platform_windows.go", "package b\nimport _ \"example.com/auditfixture/a\"\n")
	writeFixture(t, root, "src/core/core.go", "package core\n")
	writeFixture(t, root, "src/core/tag.go", "//go:build auditfixture\n\npackage core\nimport _ \"example.com/auditfixture/plugins/p\"\n")
	writeFixture(t, root, "plugins/p/p.go", "package p\n")
	t.Setenv("GOARCH", "amd64")
	t.Setenv("CGO_ENABLED", "0")
	limits := Limits{Complexity: 15, Lines: 100, Nesting: 4}
	for _, tc := range []struct {
		os, flags, from, to string
		hard                int
	}{
		{"linux", "", "a", "b", 0},
		{"windows", "", "b", "a", 0},
		{"linux", "-tags=auditfixture", "a", "b", 1},
	} {
		t.Run(tc.os+tc.flags, func(t *testing.T) {
			t.Setenv("GOOS", tc.os)
			t.Setenv("GOFLAGS", tc.flags)
			report, err := scan(root, limits, true, false)
			if err != nil {
				t.Fatal(err)
			}
			if len(report.Cycles) != 0 || report.Build.GOOS != tc.os {
				t.Fatalf("wrong build graph: %+v", report)
			}
			const p = "example.com/auditfixture/"
			edges, hard := 0, 0
			for _, edge := range report.Edges {
				if edge.From == p+tc.from && edge.To == p+tc.to {
					edges++
				}
				if edge.From == p+tc.to && edge.To == p+tc.from {
					t.Fatalf("inactive edge was included: %+v", edge)
				}
			}
			for _, finding := range report.Findings {
				if finding.Hard {
					hard++
				}
			}
			if edges != 1 || hard != tc.hard {
				t.Fatalf("wrong profile evidence: edges=%d hard=%d", edges, hard)
			}
		})
	}
}

func TestGraphValidationRejectsCorruptEvidence(t *testing.T) {
	g := FunctionGraph{
		Functions: []FunctionNode{
			{ID: "p.a", Locations: []FunctionLocation{{File: "a.go", Line: 1}}},
			{ID: "p.b", Locations: []FunctionLocation{{File: "b.go", Line: 1}}},
		},
		Calls: []CallEdge{{From: "p.a", To: "p.b", File: "a.go", Line: 2, Column: 3, Kind: "direct", Confidence: "typed"}},
		Stats: FunctionStats{Functions: 2, TotalSites: 1, ResolvedCalls: 1},
	}
	if err := validateFunctionGraph(g); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		mutate func(*FunctionGraph)
	}{
		{"missing target", func(g *FunctionGraph) { g.Calls[0].To = "missing" }},
		{"wrong source", func(g *FunctionGraph) { g.Calls[0].File = "b.go" }},
		{"missing column", func(g *FunctionGraph) { g.Calls[0].Column = 0 }},
		{"wrong confidence", func(g *FunctionGraph) { g.Calls[0].Confidence = "guess" }},
		{"incorrect count", func(g *FunctionGraph) { g.Stats.TotalSites++ }},
		{"duplicate site", func(g *FunctionGraph) {
			g.Calls = append(g.Calls, g.Calls[0])
			g.Stats.TotalSites++
			g.Stats.ResolvedCalls++
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			copy := g
			copy.Calls = append([]CallEdge(nil), g.Calls...)
			tc.mutate(&copy)
			if err := validateFunctionGraph(copy); err == nil {
				t.Fatal("accepted corrupt evidence")
			}
		})
	}
}

func TestReportDeterminism(t *testing.T) {
	root := t.TempDir()
	writeAuditFixture(t, root, 10)
	limits := Limits{Complexity: 1, Lines: 100, Nesting: 4}
	first, err := scan(root, limits, true, true)
	if err != nil {
		t.Fatal(err)
	}
	second, err := scan(root, limits, true, true)
	if err != nil {
		t.Fatal(err)
	}
	a, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(second)
	if err != nil {
		t.Fatal(err)
	}
	if string(a) != string(b) || markdown(first) != markdown(second) {
		t.Fatal("audit reports are not deterministic")
	}
}

func BenchmarkAuditGraph(b *testing.B) {
	root := b.TempDir()
	writeAuditFixture(b, root, 200)
	sources, _, err := loadSourceFiles(root, "example.com/auditfixture", true)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := buildFunctionGraph("example.com/auditfixture", sources); err != nil {
			b.Fatal(err)
		}
	}
}

func writeAuditFixture(t testing.TB, root string, count int) {
	t.Helper()
	writeFixture(t, root, "go.mod", "module example.com/auditfixture\n\ngo 1.23.0\n")
	var source strings.Builder
	source.WriteString("package audit\nfunc leaf() {}\n")
	for i := 0; i < count; i++ {
		fmt.Fprintf(&source, "func f%d() { leaf(); func() { if true { leaf() } }() }\n", i)
	}
	writeFixture(t, root, "a.go", source.String())
}

func TestSSAFlowEvidence(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "go.mod", "module example.com/auditfixture\n\ngo 1.23.0\n")
	writeFixture(t, root, "a.go", `package audit

type Runner interface { Run() }
type Worker struct{}
func (Worker) Run() {}
type Other struct{}
func (Other) Run() {}
type Unrelated struct{}
func (Unrelated) Run() {}

func left() {}
func right() {}
func branch(flag bool) {
	fn := left
	if flag { fn = right }
	fn()
}
func closure() {
	fn := func() {}
	fn()
}
func dispatch(flag bool) {
	var r Runner = Worker{}
	if flag { r = Other{} }
	r.Run()
}
func unknown(fn func(), r Runner) {
	fn()
	r.Run()
}
`)
	graph, err := scanFunctionGraph(root, "example.com/auditfixture")
	if err != nil {
		t.Fatal(err)
	}
	const p = "example.com/auditfixture."
	want := map[string][]string{}
	want[p+"branch"] = []string{p + "left", p + "right"}
	want[p+"closure"] = []string{p + "closure.<func-literal#1@a.go>"}
	want[p+"dispatch"] = []string{p + "Other.Run", p + "Worker.Run"}
	matched, enriched, unknown := 0, 0, 0
	for _, site := range graph.Unresolved {
		if site.SSAMatched {
			matched++
		}
		if site.From == p+"unknown" {
			unknown++
			if len(site.FlowTargets) != 0 {
				t.Fatalf("opaque parameter acquired guessed targets: %+v", site)
			}
			continue
		}
		expected, ok := want[site.From]
		if !ok || strings.Join(site.FlowTargets, "|") != strings.Join(expected, "|") {
			t.Fatalf("incorrect SSA evidence: %+v, want %v", site, expected)
		}
		delete(want, site.From)
		enriched++
	}
	if len(want) != 0 || unknown != 2 || matched != 5 || enriched != 3 {
		t.Fatalf("flow coverage: missing=%v unknown=%d matched=%d enriched=%d", want, unknown, matched, enriched)
	}
	c := graph.Coverage
	if c.ActiveFiles != 1 || c.TypedFiles != 1 || c.DynamicSites != 5 ||
		c.SSAMatchedSites != 5 || c.SSAEnrichedSites != 3 || graph.Stats.ResolvedCalls != 0 {
		t.Fatalf("incorrect coverage or promoted dynamic edges: %+v stats=%+v", c, graph.Stats)
	}
	t.Logf("SSA oracle: 3 enriched sites, 2 opaque parameter sites; no dynamic edges promoted")
}

func TestSSACoverageExcludesGeneratedBodies(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "go.mod", "module example.com/auditfixture\n\ngo 1.23.0\n")
	writeFixture(t, root, "a.go", "package audit\nfunc call() { generated() }\n")
	writeFixture(t, root, "generated.go", "// Code generated by fixture. DO NOT EDIT.\npackage audit\nfunc generated() {}\n")
	graph, err := scanFunctionGraph(root, "example.com/auditfixture")
	if err != nil {
		t.Fatal(err)
	}
	c := graph.Coverage
	if c.ActiveFiles != 2 || c.GeneratedFiles != 1 || c.TypedFiles != 1 ||
		c.UntypedFiles != 0 || len(graph.Unresolved) != 1 ||
		graph.Unresolved[0].Reason != "internal declaration outside graph scope" {
		t.Fatalf("generated scope mismatch: %+v %+v", c, graph.Unresolved)
	}
}

func BenchmarkAuditEndToEnd(b *testing.B) {
	root := b.TempDir()
	writeAuditFixture(b, root, 200)
	limits := Limits{Complexity: 15, Lines: 100, Nesting: 4}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		report, err := scan(root, limits, true, true)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := json.MarshalIndent(report, "", "  "); err != nil {
			b.Fatal(err)
		}
		_ = markdown(report)
	}
}

func TestSSAInterproceduralEvidence(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "go.mod", "module example.com/auditfixture\n\ngo 1.23.0\n")
	writeFixture(t, root, "a.go", `package audit

func left() {}
func right() {}
func unrelated() {}
func sink(fn func()) { fn() }
func relay(fn func()) { sink(fn) }
func entry() { relay(left); relay(right) }
func factory() func() { return left }
func pair() (int, func()) { return 0, right }
func results() { factory()(); _, f := pair(); f() }
func allocated() { f := left; p := &f; *p = right; (*p)() }
func opaque(fn func()) { fn() }
`)
	graph, err := scanFunctionGraph(root, "example.com/auditfixture")
	if err != nil {
		t.Fatal(err)
	}
	const p = "example.com/auditfixture."
	expected := map[string][]string{}
	expected[p+"sink"] = []string{p + "left", p + "right"}
	expected[p+"results"] = []string{p + "left", p + "right"}
	actual := map[string][]string{}
	for _, site := range graph.Unresolved {
		if site.From == p+"opaque" && len(site.FlowTargets) != 0 {
			t.Fatalf("opaque parameter has invented target: %+v", site)
		}
		if site.From == p+"allocated" {
			// SSA may eliminate the local allocation; right must survive.
			if !strings.Contains(strings.Join(site.FlowTargets, "|"), p+"right") {
				t.Fatalf("allocation flow lost target: %+v", site)
			}
		}
		if _, ok := expected[site.From]; ok {
			actual[site.From] = append(actual[site.From], site.FlowTargets...)
		}
		for _, target := range site.FlowTargets {
			if target == p+"unrelated" {
				t.Fatalf("unrelated target: %+v", site)
			}
		}
	}
	for from, want := range expected {
		if strings.Join(actual[from], "|") != strings.Join(want, "|") {
			t.Fatalf("%s: got %v want %v", from, actual[from], want)
		}
	}
	t.Log("interprocedural oracle: direct argument forwarding and single/multiple returns")
}

func TestSSACrossPackageAndAliasEvidence(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "go.mod", "module example.com/auditfixture\n\ngo 1.23.0\n")
	writeFixture(t, root, "helper/helper.go", `package helper

func Invoke(fn func()) { fn() }
func Store(p *func(), fn func()) { *p = fn }
func Identity(fn func()) func() { return fn }
`)
	writeFixture(t, root, "a.go", `package audit

import "example.com/auditfixture/helper"

func left() {}
func right() {}
func unrelated() {}
func cross() { helper.Invoke(left); helper.Identity(right)() }
func alias() { f := left; helper.Store(&f, right); f() }
func fields() {
	var s struct{ A, B func() }
	s.A = left
	s.B = unrelated
	s.A()
}
func capture() {
	f := left
	g := func() { f() }
	f = right
	g()
}
`)
	graph, err := scanFunctionGraph(root, "example.com/auditfixture")
	if err != nil {
		t.Fatal(err)
	}
	const p = "example.com/auditfixture."
	want := map[string][]string{}
	want["example.com/auditfixture/helper.Invoke"] = []string{p + "left"}
	want[p+"cross"] = []string{p + "right"}
	want[p+"alias"] = []string{p + "left", p + "right"}
	want[p+"fields"] = []string{p + "left"}
	want[p+"capture.<func-literal#1@a.go>"] = []string{p + "left", p + "right"}
	for _, site := range graph.Unresolved {
		if expected, ok := want[site.From]; ok {
			if strings.Join(site.FlowTargets, "|") != strings.Join(expected, "|") {
				t.Fatalf("cross-package/alias evidence: %+v, want %v", site, expected)
			}
			delete(want, site.From)
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing evidence sites: %v", want)
	}
	t.Log("cross-package and alias oracle: five labeled sites")
}

func scanFunctionGraph(root, module string) (FunctionGraph, error) {
	sources, _, err := loadSourceFiles(root, module, true)
	if err != nil {
		return FunctionGraph{}, err
	}
	return buildFunctionGraph(module, sources)
}
