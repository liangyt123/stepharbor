package main

import "testing"

func TestSemanticArchitectureOracle(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "go.mod", "module "+frameworkModule+"\n\ngo 1.23.0\n")
	writeFixture(t, root, "src/workflow/workflow.go", `package workflow
type Step struct { Next []string; Run func() }
type Spec struct { Name, Version, Start string; Steps map[string]Step }
func Build(s Spec) {}
type Stage struct{}
func Do(n string, f func()) Stage { return Stage{} }
func Flow(c any, name, version string, result func(), stages ...Stage) {}
`)
	writeFixture(t, root, "src/search/search.go", `package search
type Limits struct { MaxRounds, MaxCandidates int }
type Strategy struct { Generate, Update, Stop func() }
`)
	writeFixture(t, root, "src/dag/dag.go", `package dag
type Node struct { ID string; DependsOn []string }
`)
	writeFixture(t, root, "plugins/cache/cache.go", `package cache
type Reader struct{}
func BindReader() *Reader { return nil }
func (*Reader) Get(k string) {}
`)
	writeFixture(t, root, "examples/demo/main.go", `package main
import (
	"github.com/liangyt123/stepharbor/src/workflow"
	"github.com/liangyt123/stepharbor/src/search"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/plugins/cache"
)
type Fake struct { Name string }
func main() {
	const first = "first"
	workflow.Build(workflow.Spec{Name:"trial",Version:"1",Start:first,Steps:map[string]workflow.Step{
		first:{Next:[]string{"second"},Run:func(){}},
		"second":{Run:func(){}},
	}})
	workflow.Flow(nil,"flow","1",func(){},workflow.Do("alpha",func(){}),workflow.Do("beta",func(){}))
	_ = search.Limits{MaxRounds:2,MaxCandidates:5}
	_ = search.Strategy{Generate:func(){},Update:func(){},Stop:func(){}}
	cache.BindReader().Get("key")
	_ = []dag.Node{{ID:"parent"}, {ID:"child", DependsOn:[]string{"parent"}}}
	_ = Fake{Name:"not a workflow"}
}
`)
	report, err := scan(root, Limits{Complexity: 15, Lines: 100, Nesting: 4}, false, true)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, site := range report.Semantics {
		if site.File != "examples/demo/main.go" {
			continue
		}
		seen[site.Kind]++
		if site.Kind == "cache" && site.Identity == frameworkModule+"/plugins/cache.Reader.Get" {
			if len(site.Links) != 1 || site.Links[0].Role != "Receiver" || site.Links[0].Identity != frameworkModule+"/plugins/cache.BindReader" || site.Links[0].Target == site.ID {
				t.Fatalf("missing cache receiver provenance: %+v", site)
			}
		}
		if site.Kind == "dag-batch" {
			if site.Partial || len(site.Nodes) != 2 || site.Nodes[1].Name != "child" || !site.Nodes[1].NextKnown || len(site.Nodes[1].Next) != 1 || site.Nodes[1].Next[0] != "parent" {
				t.Fatalf("missing DAG parent edge: %+v", site)
			}
		}
		if site.Kind == "workflow" {
			if site.Partial || len(site.Nodes) != 2 || !site.Nodes[0].NextKnown || len(site.Nodes[0].Next) != 1 || site.Nodes[0].Next[0] != site.Nodes[1].Name {
				t.Fatalf("missing declared topology: %+v", site)
			}
		}
		if site.Kind == "configuration" && (len(site.Fields) != 2 || !site.Fields[0].Known || site.Fields[0].Constant != "2") {
			t.Fatalf("missing constant configuration: %+v", site)
		}
	}
	for kind, want := range map[string]int{"workflow": 2, "configuration": 1, "search-strategy": 1, "cache": 2, "dag-batch": 1, "dag-node": 2} {
		if seen[kind] != want {
			t.Errorf("%s: got %d want %d", kind, seen[kind], want)
		}
	}
}
