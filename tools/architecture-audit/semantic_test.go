package main

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strings"
	"testing"
)

func containsSemanticField(fields []SemanticField, name string) bool {
	for _, field := range fields {
		if field.Name == name {
			return true
		}
	}
	return false
}

func hasSemanticLink(links []SemanticLink, role, identity string) bool {
	for _, link := range links {
		if link.Role == role && link.Identity == identity {
			return true
		}
	}
	return false
}

func TestSemanticDurationDisplay(t *testing.T) {
	pkg := types.NewPackage("time", "time")
	duration := types.NewNamed(types.NewTypeName(token.NoPos, pkg, "Duration", nil), types.Typ[types.Int64], nil)
	expr := &ast.BasicLit{Kind: token.INT, Value: "120000000000"}
	s := sourceFile{fset: token.NewFileSet(), info: &types.Info{Types: map[ast.Expr]types.TypeAndValue{
		expr: {Type: duration, Value: constant.MakeInt64(120000000000)},
	}}}
	got := semanticValue(s, "Timeout", expr)
	if got.Display != "2m0s" || got.Constant != "120000000000" || !got.Known {
		t.Fatalf("duration: %+v", got)
	}
	s.info.Types[expr] = types.TypeAndValue{Type: types.Typ[types.Int64], Value: constant.MakeInt64(120000000000)}
	if got := semanticValue(s, "Count", expr); got.Display != "" || got.Constant != "120000000000" {
		t.Fatalf("ordinary integer: %+v", got)
	}
}

func TestSemanticArchitectureOracle(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "go.mod", "module "+frameworkModule+"\n\ngo 1.23.0\n")
	writeFixture(t, root, "src/recovery/policy.go", `package recovery
import "time"
type Policy struct { MaxAttempts int; BaseDelay, MaxDelay time.Duration }
func (p Policy) Normalized() Policy {
	if p.MaxAttempts == 0 { p.MaxAttempts = 3 }
	if p.BaseDelay == 0 { p.BaseDelay = time.Second }
	if p.MaxDelay == 0 { p.MaxDelay = time.Minute }
	return p
}
func (p Policy) Decide(attempt int, cause error, now time.Time) bool {
	if cause == nil || attempt >= p.MaxAttempts { return true }
	return false
}
`)
	writeFixture(t, root, "src/worker/defaults.go", `package worker
import "time"
type Config struct { Timeout time.Duration }
func applyWorkerDefaults(cfg *Config) {
	if cfg.Timeout == 0 { cfg.Timeout = 20 * time.Second }
}
`)
	writeFixture(t, root, "src/workflow/defaults.go", `package workflow
type Config struct { MaxInlineSteps int }
func validateSpecHeader(cfg *Config) {
	if cfg.MaxInlineSteps == 0 { cfg.MaxInlineSteps = 8 }
}
`)
	writeFixture(t, root, "src/workflow/workflow.go", `package workflow
type Async struct { Start, OnEvent, OnTimeout, EventKey func(); Timeout int }
type Step struct { Next []string; Run func(); Async *Async }
type Spec struct { Name, Version, Start string; Steps map[string]Step }
func Build(s Spec) {}
type Stage struct{}
func (s Stage) To(next ...string) Stage { return s }
func Do(n string, f func()) Stage { return Stage{} }
func Flow(c any, name, version string, result func(), stages ...Stage) {}
`)
	writeFixture(t, root, "src/search/search.go", `package search
type Limits struct { MaxRounds, MaxCandidates int }
type Strategy struct { Generate, Update, Stop func() }
`)
	writeFixture(t, root, "src/dag/dag.go", `package dag
type Node struct { ID string; Input int; DependsOn []string }
type Limits struct { MaxNodes, MaxParallel int }
`)
	writeFixture(t, root, "api.go", `package stepharbor
import "github.com/liangyt123/stepharbor/src/dag"
type GraphHandle struct{}
func (*GraphHandle) Submit(_ any, _ string, _ []dag.Node) {}
`)
	writeFixture(t, root, "plugins/workflow/registry.go", `package workflow
import "github.com/liangyt123/stepharbor/src/dag"
type Capability struct { Name, Version, Description string; InputSchema []byte; Validate, Execute func() }
type Registry struct{}
func NewRegistry() *Registry { return &Registry{} }
func (*Registry) Register(Capability) error { return nil }
func BindDAG(_ any, _ any, _, _ string, _ dag.Limits, _ *Registry) (any, error) { return nil, nil }
`)
	writeFixture(t, root, "src/service/wire/descriptor.go", `package wire
type Descriptor struct { Name, Description string; InputSchema []byte; MaxNodes, MaxParallel int }
`)
	writeFixture(t, root, "src/service/registry.go", `package service
import "github.com/liangyt123/stepharbor/src/service/wire"
type Descriptor = wire.Descriptor
type Registry struct{}
func NewRegistry() *Registry { return &Registry{} }
func RegisterGraph(_ *Registry, _ Descriptor, _ any, _ any) error { return nil }
`)
	writeFixture(t, root, "plugins/cache/cache.go", `package cache
type Reader struct{}
func BindReader() *Reader { return nil }
func (*Reader) Get(k string) {}
`)
	writeFixture(t, root, "examples/demo/main.go", `package main
import (
	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/plugins/workflow"
	"github.com/liangyt123/stepharbor/src/service"
	engineworkflow "github.com/liangyt123/stepharbor/src/workflow"
	"github.com/liangyt123/stepharbor/src/search"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/recovery"
	"github.com/liangyt123/stepharbor/plugins/cache"
	"time"
)
type Fake struct { Name string }
func registerCapability(r *workflow.Registry, c workflow.Capability) error { return r.Register(c) }
func helperValue(v int) int {
	if v > 0 { return v + 1 }
	return 0
}
func buildGraph(depth int) []dag.Node {
	nodes := make([]dag.Node, 0, depth+2)
	nodes = append(nodes, dag.Node{ID:"context"})
	var add func(string, int)
	add = func(path string, remaining int) {
		deps := []string{"context"}
		if remaining > 0 {
			add(path+"a", remaining-1)
		}
		nodes = append(nodes, dag.Node{ID:path, Input:remaining, DependsOn:deps})
	}
	add("q", depth)
	return nodes
}
func main() {
	const first = "first"
	engineworkflow.Build(engineworkflow.Spec{Name:"trial",Version:"1",Start:first,Steps:map[string]engineworkflow.Step{
		first:{Next:[]string{"second"},Run:func(){ if first == "first" { _ = helperValue(1) } }},
		"second":{Async:&engineworkflow.Async{
			Start:func(){}, OnEvent:func(){},
			OnTimeout:func(){ if first == "second" {} },
			EventKey:func(){}, Timeout:30,
		}},
	}})
	engineworkflow.Flow(nil,"flow","1",func(){},engineworkflow.Do("head",func(){}),engineworkflow.Do("tail",func(){}))
	engineworkflow.Flow(nil,"routed","1",func(){},engineworkflow.Do("alpha",func(){ if first == "first" {} }).To("gamma","beta"),engineworkflow.Do("beta",func(){}).To(),engineworkflow.Do("gamma",func(){}))
	_ = search.Limits{MaxRounds:2,MaxCandidates:5}
	stage := 0
	_ = search.Strategy{
		Generate:func(){ if first == "first" {} },
		Update:func(){ stage++ },
		Stop:func(){ if stage == 2 {} },
	}
	policy := recovery.Policy{}
	_ = policy.Decide(1, nil, time.Now())
	cache.BindReader().Get("key")
	_ = []dag.Node{{ID:"parent"}, {ID:"child", DependsOn:[]string{"parent"}}}
	_ = Fake{Name:"not a workflow"}
	h := &stepharbor.GraphHandle{}
	h.Submit(nil, "run", buildGraph(2))
	capabilities := workflow.NewRegistry()
	_ = registerCapability(capabilities, workflow.Capability{Name:"math.add", Version:"1", InputSchema:[]byte("{}")})
	binding, _ := workflow.BindDAG(nil, nil, "workflow-runtime", "1", dag.Limits{MaxNodes:64, MaxParallel:8}, capabilities)
	registry := service.NewRegistry()
	_ = service.RegisterGraph(registry, service.Descriptor{Name:"workflow-runtime", InputSchema:[]byte("{}"), MaxNodes:64, MaxParallel:8}, binding, nil)
}
`)
	report, err := scan(root, Limits{Complexity: 15, Lines: 100, Nesting: 4}, false, true)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	defaults := map[string]bool{}
	helperSummary := false
	for _, site := range report.Semantics {
		if site.Kind == "framework-default" {
			target, value := "", ""
			for _, field := range site.Fields {
				if field.Name == "Target" {
					target = field.Expression
				}
				if field.Name == "Value" {
					value = field.Expression
				}
			}
			if strings.Contains(site.Identity, "src/worker.applyWorkerDefaults") &&
				target == "cfg.Timeout" && strings.Contains(value, "20") {
				defaults["worker-timeout"] = true
			}
			if strings.Contains(site.Identity, "src/workflow.validateSpecHeader") &&
				target == "cfg.MaxInlineSteps" && strings.Contains(value, "8") {
				defaults["workflow-inline-steps"] = true
			}
			if strings.Contains(site.Identity, "src/recovery.Policy.Normalized") {
				if target == "p.MaxAttempts" && strings.Contains(value, "3") {
					defaults["recovery-attempts"] = true
				}
				if target == "p.BaseDelay" && strings.Contains(value, "time.Second") {
					defaults["recovery-base-delay"] = true
				}
				if target == "p.MaxDelay" && strings.Contains(value, "time.Minute") {
					defaults["recovery-max-delay"] = true
				}
			}
		}
		if site.File != "examples/demo/main.go" {
			continue
		}
		seen[site.Kind]++
		if site.Kind == "cache" && site.Identity == frameworkModule+"/plugins/cache.Reader.Get" {
			if len(site.Links) != 1 || site.Links[0].Role != "Receiver" || site.Links[0].Identity != frameworkModule+"/plugins/cache.BindReader" || site.Links[0].Target == site.ID {
				t.Fatalf("missing cache receiver provenance: %+v", site)
			}
		}
		if site.Kind == "dag-construction" && len(site.Nodes) == 1 && site.Nodes[0].Name == "path" {
			if site.Identity != frameworkModule+"/examples/demo.buildGraph" || site.Nodes[0].NextKnown ||
				!containsSemanticField(site.Fields, "ControlFlow") ||
				!containsSemanticField(site.Fields, "RecursiveClosureCall") {
				t.Fatalf("missing dynamic DAG construction rule: %+v", site)
			}
		}
		if site.Kind == "dag-operation" && site.Identity == frameworkModule+".GraphHandle.Submit" {
			if !hasSemanticLink(site.Links, "Nodes", frameworkModule+"/examples/demo.buildGraph") {
				t.Fatalf("missing submit-to-dynamic-builder source link: %+v", site)
			}
		}
		if site.Kind == "capability-registration" && site.Identity == frameworkModule+"/plugins/workflow.Registry.Register" {
			if !hasSemanticLink(site.Links, "Capability", frameworkModule+"/plugins/workflow.Capability") ||
				!hasSemanticLink(site.Links, "Receiver", frameworkModule+"/plugins/workflow.NewRegistry") {
				t.Fatalf("missing capability registry provenance: %+v", site)
			}
		}
		if site.Kind == "definition-binding" && site.Identity == frameworkModule+"/plugins/workflow.BindDAG" {
			if !hasSemanticLink(site.Links, "RegisteredCapability", frameworkModule+"/plugins/workflow.Registry.Register") {
				t.Fatalf("missing BindDAG registered-capability provenance: %+v", site)
			}
		}
		if site.Kind == "dynamic-dag-service" && site.Identity == frameworkModule+"/src/service.RegisterGraph" {
			if !hasSemanticLink(site.Links, "Descriptor", frameworkModule+"/src/service/wire.Descriptor") ||
				!hasSemanticLink(site.Links, "Handle", frameworkModule+"/plugins/workflow.BindDAG") {
				t.Fatalf("missing dynamic graph service provenance: %+v", site)
			}
		}
		if site.Kind == "example-call" && site.Identity == frameworkModule+"/examples/demo.helperValue" {
			control, returned := false, false
			for _, field := range site.Fields {
				control = control || (field.Name == "Callee.ControlFlow" && strings.Contains(field.Expression, "v > 0"))
				returned = returned || (field.Name == "Callee.Return" && strings.Contains(field.Expression, "v + 1"))
			}
			helperSummary = control && returned
		}
		if site.Kind == "recovery" && site.Identity == frameworkModule+"/src/recovery.Policy.Decide" {
			if len(site.Fields) != 3 || !site.Fields[0].Known || site.Fields[0].Constant != "1" {
				t.Fatalf("missing typed recovery decision inputs: %+v", site)
			}
		}
		routed := site.Identity == frameworkModule+"/src/workflow.Flow" && len(site.Fields) > 1 && site.Fields[1].Constant == "routed"
		if routed {
			if site.Partial || len(site.Nodes) != 3 {
				t.Fatalf("missing explicit Flow branches: %+v", site)
			}
			alpha, beta, gamma := site.Nodes[0], site.Nodes[1], site.Nodes[2]
			if !alpha.NextKnown || strings.Join(alpha.Next, ",") != "gamma,beta" ||
				!beta.NextKnown || len(beta.Next) != 0 || !gamma.NextKnown || len(gamma.Next) != 0 {
				t.Fatalf("incorrect declared Flow edges: %+v", site.Nodes)
			}
			for _, node := range site.Nodes {
				if node.Name != "alpha" {
					continue
				}
				callbacks := map[string]SemanticCallback{}
				for _, callback := range node.Callbacks {
					callbacks[callback.Name] = callback
				}
				if callbacks["Run"].Identity == "" ||
					!containsSemanticField(callbacks["Run"].Fields, "ControlFlow") {
					t.Fatalf("missing Flow stage callback control flow: %+v", node)
				}
			}
		}
		if site.Kind == "workflow" && site.Identity == frameworkModule+"/src/workflow.Spec" {
			for _, node := range site.Nodes {
				if node.Name == "first" {
					callbacks := map[string]SemanticCallback{}
					for _, callback := range node.Callbacks {
						callbacks[callback.Name] = callback
					}
					if callbacks["Run"].Identity == "" ||
						!containsSemanticField(callbacks["Run"].Fields, "ControlFlow") {
						t.Fatalf("missing synchronous Run callback semantics: %+v", node)
					}
				}
				if node.Name != "second" {
					continue
				}
				callbacks := map[string]SemanticCallback{}
				for _, callback := range node.Callbacks {
					callbacks[callback.Name] = callback
				}
				if callbacks["OnTimeout"].Identity == "" ||
					!containsSemanticField(callbacks["OnTimeout"].Fields, "ControlFlow") ||
					len(callbacks) != 4 {
					t.Fatalf("missing async timeout/event callback provenance: %+v", node)
				}
				if !containsSemanticField(node.Fields, "Async.Timeout") {
					t.Fatalf("missing async timeout configuration: %+v", node.Fields)
				}
			}
		}
		if site.Kind == "search-strategy" {
			callbacks := map[string]SemanticNode{}
			for _, node := range site.Nodes {
				callbacks[node.Name] = node
			}
			hasField := func(node SemanticNode, name, fragment string) bool {
				for _, field := range node.Fields {
					if field.Name == name && strings.Contains(field.Expression, fragment) {
						return true
					}
				}
				return false
			}
			if !hasField(callbacks["Generate"], "ControlFlow", "first") ||
				!hasField(callbacks["Update"], "StateMutation", "stage ++") ||
				!hasField(callbacks["Stop"], "ControlFlow", "stage == 2") {
				t.Fatalf("missing search callback control-flow/state evidence: %+v", site.Nodes)
			}
		}
		if site.Kind == "dag-batch" {
			if site.Partial || len(site.Nodes) != 2 || site.Nodes[1].Name != "child" || !site.Nodes[1].NextKnown || len(site.Nodes[1].Next) != 1 || site.Nodes[1].Next[0] != "parent" {
				t.Fatalf("missing DAG parent edge: %+v", site)
			}
		}
		if site.Kind == "workflow" && !routed {
			if site.Partial || len(site.Nodes) != 2 || !site.Nodes[0].NextKnown || len(site.Nodes[0].Next) != 1 || site.Nodes[0].Next[0] != site.Nodes[1].Name {
				t.Fatalf("missing declared topology: %+v", site)
			}
		}
		if site.Kind == "configuration" && site.Identity == frameworkModule+"/src/search.Limits" {
			fields := map[string]SemanticField{}
			for _, field := range site.Fields {
				fields[field.Name] = field
			}
			if !fields["MaxRounds"].Known || fields["MaxRounds"].Constant != "2" ||
				!fields["MaxCandidates"].Known || fields["MaxCandidates"].Constant != "5" {
				t.Fatalf("missing constant search limits: %+v", site)
			}
		}
	}
	if !helperSummary {
		t.Fatal("missing cross-function helper control-flow and return summary")
	}
	if !defaults["worker-timeout"] || !defaults["workflow-inline-steps"] ||
		!defaults["recovery-attempts"] || !defaults["recovery-base-delay"] || !defaults["recovery-max-delay"] {
		t.Fatalf("missing framework-owned default provenance: %+v", defaults)
	}
	if seen["configuration"] < 3 || seen["dag-node"] < 2 {
		t.Fatalf("missing typed configuration or DAG node evidence: %+v", seen)
	}
	for kind, want := range map[string]int{"workflow": 3, "search-strategy": 1, "cache": 2, "dag-batch": 1,
		"capability-registry": 1, "capability-registration": 1, "definition-binding": 1,
		"service-registry": 1, "dynamic-dag-service": 1, "dag-construction": 2, "recovery": 1} {
		if seen[kind] != want {
			t.Errorf("%s: got %d want %d", kind, seen[kind], want)
		}
	}
}
