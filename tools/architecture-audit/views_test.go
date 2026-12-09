package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnsureOutputDirectory(t *testing.T) {
	prefix := filepath.Join(t.TempDir(), "nested", "report")
	if err := ensureOutputDirectory(prefix); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Dir(prefix)); err != nil || !info.IsDir() {
		t.Fatalf("output directory was not created: info=%v err=%v", info, err)
	}
}

func TestArchitectureOverviewUsesCurrentPackageEdges(t *testing.T) {
	packages := []Package{
		{Name: "example.com/app"},
		{Name: "example.com/app/src/workflow"},
		{Name: "example.com/app/src/worker"},
		{Name: "example.com/app/plugins/storage"},
		{Name: "example.com/app/examples/demo"},
	}
	edges := []Edge{
		{From: "example.com/app", To: "example.com/app/src/workflow"},
		{From: "example.com/app", To: "example.com/app/src/workflow", File: "a.go", Line: 9},
		{From: "example.com/app", To: "example.com/app/src/worker"},
		{From: "example.com/app/src/worker", To: "example.com/app/plugins/storage"},
		{From: "example.com/app/examples/demo", To: "example.com/app"},
	}
	got := architectureOverviewMermaid("example.com/app", packages, edges)
	for _, want := range []string{
		"Public facade (1 packages)",
		"Core runtime (2 packages)",
		"Optional plugins (1 packages)",
		"Business examples (1 packages)",
		"root -->|\"2 package pairs\"| core",
		"core -->|\"1 package pairs\"| plugins",
		"examples -->|\"1 package pairs\"| root",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("overview missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "plugins -->|") {
		t.Fatalf("unexpected reverse dependency edge:\n%s", got)
	}
}

func TestCallFlowMermaidFocusLimitAndDeterminism(t *testing.T) {
	graph := FunctionGraph{
		Functions: []FunctionNode{
			{ID: "main", Package: "example.com/app/examples/math", Name: "main", Kind: "function", Locations: []FunctionLocation{{File: "examples/math/main.go", Line: 10}}},
			{ID: "cli", Package: "example.com/app/examples/math", Name: "cli", Kind: "function", Locations: []FunctionLocation{{File: "examples/math/main.go", Line: 20}}},
			{ID: "research", Package: "example.com/app/examples/math", Name: "research", Kind: "function", Locations: []FunctionLocation{{File: "examples/math/research.go", Line: 30}}},
			{ID: "proof", Package: "example.com/app/examples/math", Name: "proof", Kind: "function", Locations: []FunctionLocation{{File: "examples/math/proof.go", Line: 40}}},
			{ID: "outside", Package: "example.com/app/examples/other", Name: "outside", Kind: "function", Locations: []FunctionLocation{{File: "examples/other/main.go", Line: 5}}},
		},
		Calls: []CallEdge{
			{From: "main", To: "cli"},
			{From: "cli", To: "research"},
			{From: "cli", To: "proof"},
			{From: "research", To: "proof"},
			{From: "outside", To: "proof"},
		},
		Candidates: []CallEdge{{From: "research", To: "proof"}},
	}
	first := callFlowMermaid("example.com/app", "examples/math", graph, 2)
	second := callFlowMermaid("example.com/app", "examples/math", graph, 2)
	if first != second {
		t.Fatal("call-flow diagram is not deterministic")
	}
	if strings.Contains(first, "examples/other") {
		t.Fatalf("focus leaked another package into diagram:\n%s", first)
	}
	if !strings.Contains(first, "Bounded view: 1 source files and 0 file edges omitted") {
		t.Fatalf("expected omitted file count:\n%s", first)
	}
	if !strings.Contains(first, "typed calls") {
		t.Fatalf("expected typed call edge:\n%s", first)
	}
}

func TestCallFlowMermaidBoundsEdges(t *testing.T) {
	graph := FunctionGraph{}
	for i := 0; i < 8; i++ {
		graph.Functions = append(graph.Functions, FunctionNode{
			ID: fmt.Sprintf("f%d", i), Package: "example.com/app/examples/demo",
			Name: fmt.Sprintf("f%d", i), Kind: "function",
			Locations: []FunctionLocation{{File: fmt.Sprintf("examples/demo/f%d.go", i), Line: 1}},
		})
	}
	for from := 0; from < 8; from++ {
		for to := 0; to < 8; to++ {
			if from != to {
				graph.Calls = append(graph.Calls, CallEdge{
					From: fmt.Sprintf("f%d", from), To: fmt.Sprintf("f%d", to),
				})
			}
		}
	}
	got := callFlowMermaid("example.com/app", "examples/demo", graph, 16)
	if !strings.Contains(got, "0 source files and 8 file edges omitted") {
		t.Fatalf("expected the edge budget to be reported:\n%s", got)
	}
}

func TestArchitectureMarkdownExplainsStaticLimitations(t *testing.T) {
	report := Report{Module: "example.com/app"}
	got := architectureMarkdown(report, "examples/math", 12)
	for _, want := range []string{
		"regenerated from the selected Go build",
		"not the actual business workflow",
		"review candidates, not automatic refactoring instructions",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("markdown missing %q", want)
		}
	}
}
