package main

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/constant"
	"go/format"
	"go/types"
	"strconv"
	"strings"
)

// SemanticSite records typed declarations and calls, not runtime observations.
// Source expressions retain symbolic values; only compiler constants are exact.
type SemanticSite struct {
	Kind, Identity, Owner, File string
	Line, Column                int
	Fields                      []SemanticField
	Nodes                       []SemanticNode
	Partial                     bool
	Links                       []SemanticLink
	ID                          string
}

type SemanticField struct {
	Name, Expression, Constant string
	Known, Truncated           bool
}

type SemanticNode struct {
	Name, Kind, Handler string
	Line                int
	Next                []string
	NextKnown           bool
	Fields              []SemanticField
	Callback            string
}

func semanticType(t types.Type) string {
	if t == nil {
		return ""
	}
	t = types.Unalias(t)
	if p, ok := t.(*types.Pointer); ok {
		t = types.Unalias(p.Elem())
	}
	if n, ok := t.(*types.Named); ok && n.Obj().Pkg() != nil {
		return n.Obj().Pkg().Path() + "." + n.Obj().Name()
	}
	return ""
}

func semanticValue(s sourceFile, name string, expr ast.Expr) SemanticField {
	f := SemanticField{Name: name}
	if expr == nil {
		return f
	}
	var out bytes.Buffer
	_ = format.Node(&out, s.fset, expr)
	runes := []rune(out.String())
	if len(runes) > 1600 {
		runes = runes[:1600]
		f.Truncated = true
	}
	f.Expression = string(runes)
	if v := s.info.Types[expr].Value; v != nil {
		f.Known = true
		f.Constant = v.ExactString()
		if v.Kind() == constant.String {
			f.Constant = constant.StringVal(v)
		}
	}
	return f
}

func semanticFields(s sourceFile, lit *ast.CompositeLit) []SemanticField {
	var fields []SemanticField
	for _, elt := range lit.Elts {
		if kv, ok := elt.(*ast.KeyValueExpr); ok {
			if key, ok := kv.Key.(*ast.Ident); ok {
				fields = append(fields, semanticValue(s, key.Name, kv.Value))
			}
		}
	}
	return fields
}

func semanticField(lit *ast.CompositeLit, key string) ast.Expr {
	for _, elt := range lit.Elts {
		if kv, ok := elt.(*ast.KeyValueExpr); ok {
			if id, ok := kv.Key.(*ast.Ident); ok && id.Name == key {
				return kv.Value
			}
		}
	}
	return nil
}

func semanticStrings(s sourceFile, expr ast.Expr) ([]string, bool) {
	if expr == nil || s.info.Types[expr].IsNil() {
		return nil, true // omitted or explicit nil Next has no declared edges
	}
	lit, ok := ast.Unparen(expr).(*ast.CompositeLit)
	if !ok {
		return nil, false
	}
	var values []string
	for _, elt := range lit.Elts {
		v := s.info.Types[elt].Value
		if v == nil || v.Kind() != constant.String {
			return values, false
		}
		values = append(values, constant.StringVal(v))
	}
	return values, true
}

func semanticID(s sourceFile, call *ast.CallExpr) string {
	if fn := mechanismCallee(s.info, call); fn != nil {
		b := graphBuilder{}
		return b.functionID(fn)
	}
	return ""
}

func specNodes(s sourceFile, lit *ast.CompositeLit) ([]SemanticNode, bool) {
	steps := semanticField(lit, "Steps")
	if steps == nil {
		return nil, true
	}
	m, ok := ast.Unparen(steps).(*ast.CompositeLit)
	if !ok {
		return nil, true
	}
	var nodes []SemanticNode
	partial := false
	for _, elt := range m.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			partial = true
			continue
		}
		v := s.info.Types[kv.Key].Value
		if v == nil || v.Kind() != constant.String {
			partial = true
			continue
		}
		node := SemanticNode{Name: constant.StringVal(v), Kind: "Step", Line: s.fset.PositionFor(kv.Pos(), false).Line}
		switch step := ast.Unparen(kv.Value).(type) {
		case *ast.CompositeLit:
			node.Fields = semanticFields(s, step)
			node.Next, node.NextKnown = semanticStrings(s, semanticField(step, "Next"))
			if handler := semanticField(step, "Run"); handler != nil {
				node.Handler = semanticValue(s, "Run", handler).Expression
			} else if handler := semanticField(step, "Async"); handler != nil {
				node.Kind = "Async"
				node.Handler = semanticValue(s, "Async", handler).Expression
			}
		case *ast.CallExpr:
			id := semanticID(s, step)
			switch id {
			case frameworkModule + "/src/workflow.OperationStep", frameworkModule + "/src/workflow.CallStep", frameworkModule + "/plugins/matching.WorkflowStep":
				if len(step.Args) > 1 {
					node.Next, node.NextKnown = semanticStrings(s, step.Args[0])
					node.Kind = id[strings.LastIndex(id, ".")+1:]
				}
			}
			node.Handler = semanticValue(s, "handler", step).Expression
		default:
			node.Handler = semanticValue(s, "handler", kv.Value).Expression
		}
		partial = partial || !node.NextKnown
		nodes = append(nodes, node)
	}
	return nodes, partial
}

func flowNodes(s sourceFile, call *ast.CallExpr) ([]SemanticNode, bool) {
	var nodes []SemanticNode
	partial := call.Ellipsis.IsValid() || len(call.Args) < 5
	if len(call.Args) < 5 {
		return nodes, true
	}
	for _, arg := range call.Args[4:] {
		stage, ok := ast.Unparen(arg).(*ast.CallExpr)
		if !ok || len(stage.Args) < 2 {
			return nodes, true
		}
		kind := strings.TrimPrefix(semanticID(s, stage), frameworkModule+"/src/workflow.")
		switch kind {
		case "Do", "Transform", "Compute", "Await":
		default:
			return nodes, true
		}
		name := semanticValue(s, "Name", stage.Args[0])
		if !name.Known || s.info.Types[stage.Args[0]].Value.Kind() != constant.String {
			return nodes, true
		}
		node := SemanticNode{Name: name.Constant, Kind: kind, Line: s.fset.PositionFor(stage.Pos(), false).Line,
			Handler: semanticValue(s, "handler", stage.Args[1]).Expression}
		if len(nodes) > 0 {
			nodes[len(nodes)-1].Next = []string{node.Name}
			nodes[len(nodes)-1].NextKnown = true
		}
		nodes = append(nodes, node)
	}
	if len(nodes) > 0 && !partial {
		nodes[len(nodes)-1].NextKnown = true
	}
	return nodes, partial
}

func semanticLiteral(s sourceFile, lit *ast.CompositeLit) (SemanticSite, bool) {
	id := semanticType(s.info.TypeOf(lit))
	if typ := s.info.TypeOf(lit); typ != nil {
		if slice, ok := typ.Underlying().(*types.Slice); ok && semanticType(slice.Elem()) == frameworkModule+"/src/dag.Node" {
			return semanticDAGBatch(s, lit), true
		}
	}
	kind := ""
	switch id {
	case frameworkModule + "/src/workflow.Spec":
		kind = "workflow"
	case frameworkModule + "/src/search.Strategy":
		kind = "search-strategy"
	case frameworkModule + "/src/dag.Node":
		kind = "dag-node"
	case frameworkModule + "/plugins/harness.Config", frameworkModule + "/plugins/workflow.Capability",
		frameworkModule + "/plugins/retrieval.ScanConfig", frameworkModule + "/src/search.Limits", frameworkModule + "/src/dag.Limits",
		frameworkModule + ".Config", frameworkModule + "/src/worker.Config",
		frameworkModule + "/src/operation.Config", frameworkModule + "/src/batch.ProcessorConfig",
		frameworkModule + "/src/scheduler.ResourceConfig":
		kind = "configuration"
	default:
		if strings.HasPrefix(id, frameworkModule+"/plugins/cache.") || strings.HasPrefix(id, frameworkModule+"/plugins/cache/") {
			kind = "cache"
		}
	}
	if kind == "" {
		return SemanticSite{}, false
	}
	site := SemanticSite{Kind: kind, Identity: id, Fields: semanticFields(s, lit)}
	if kind == "workflow" {
		site.Nodes, site.Partial = specNodes(s, lit)
	}
	return site, true
}

func semanticCall(s sourceFile, call *ast.CallExpr) (SemanticSite, bool) {
	id := semanticID(s, call)
	var kind string
	var names []string
	switch id {
	case frameworkModule + "/src/workflow.Flow":
		kind, names = "workflow", []string{"Codec", "Name", "Version", "Result"}
	case frameworkModule + ".Bind":
		kind, names = "workflow-binding", []string{"App", "Plan"}
	case frameworkModule + ".RunFlow":
		kind, names = "workflow-binding", []string{"Context", "Config", "Plan", "ID", "Input"}
	case frameworkModule + ".RunSearch":
		kind, names = "search-binding", []string{"Context", "Config", "Name", "Version", "Limits", "Strategy", "Child", "ID", "Input"}
	case frameworkModule + ".BindSearch":
		kind, names = "search-binding", []string{"App", "Name", "Version", "Limits", "Strategy", "Child"}
	case frameworkModule + "/src/search.Build":
		kind, names = "search-binding", []string{"Name", "Version", "Limits", "Strategy", "Child", "Backend"}
	case frameworkModule + ".BindDAG":
		kind, names = "dag-binding", []string{"App", "Name", "Version", "Limits", "Child"}
	case frameworkModule + ".Open":
		kind, names = "application", []string{"Context", "Config"}
	case frameworkModule + ".BindTask":
		kind, names = "task-binding", []string{"App", "Name", "Version", "Handler"}
	case frameworkModule + ".RunTask":
		kind, names = "task-binding", []string{"Context", "Config", "Name", "Version", "ID", "Input", "Handler"}
	case frameworkModule + ".FanOut":
		kind, names = "fanout-binding", []string{"App", "Name", "Version", "MaxItems", "Timeout", "Split", "Child", "Collect"}
	case frameworkModule + ".BindTree":
		kind, names = "tree-binding", []string{"App", "Builder"}
	case frameworkModule + ".RunTree":
		kind, names = "tree-binding", []string{"Context", "Config", "Builder", "ID", "Input"}
	case frameworkModule + "/plugins/harness.Build":
		kind, names = "harness-binding", []string{"Config"}
	case frameworkModule + "/plugins/workflow.BindDAG":
		kind, names = "definition-binding", []string{"App", "Codec", "Name", "Version", "Limits", "Registry"}
	case "net/http.ServeMux.Handle", "net/http.ServeMux.HandleFunc":
		kind, names = "http-route", []string{"Pattern", "Handler"}
	default:
		switch {
		case strings.HasPrefix(id, frameworkModule+"/plugins/cache.") || strings.HasPrefix(id, frameworkModule+"/plugins/cache/"):
			kind = "cache"
		case strings.HasPrefix(id, frameworkModule+"/plugins/storage/") || id == "github.com/libtnb/sqlite.Open" || id == "gorm.io/gorm.Open":
			kind = "storage"
		case strings.HasPrefix(id, frameworkModule+"/plugins/matching."):
			kind = "matching"
		case strings.HasPrefix(id, frameworkModule+"/plugins/retrieval."):
			kind = "retrieval"
		case strings.HasPrefix(id, frameworkModule+"/plugins/workflow."):
			kind = "definition-operation"
		case strings.HasPrefix(id, frameworkModule+"/plugins/search."):
			kind = "search-operation"
		case strings.HasPrefix(id, frameworkModule+"/src/resource."):
			kind = "resource"
		case strings.HasPrefix(id, frameworkModule+"/src/rank."):
			kind = "rank"
		case strings.HasPrefix(id, frameworkModule+"/src/operation."):
			kind = "operation"
		case strings.HasPrefix(id, frameworkModule+"/src/batch."):
			kind = "batch"
		case strings.HasPrefix(id, frameworkModule+".GraphHandle."):
			kind = "dag-operation"
			switch strings.TrimPrefix(id, frameworkModule+".GraphHandle.") {
			case "Run", "Submit", "Create", "Append":
				names = []string{"Context", "ID", "Nodes"}
			}
		case id == frameworkModule+"/src/workflow.Plan.NewWorker" || id == frameworkModule+"/src/worker.New":
			kind = "worker"
		}
	}
	if kind == "" {
		return SemanticSite{}, false
	}
	site := SemanticSite{Kind: kind, Identity: id}
	for i, arg := range call.Args {
		if i < len(names) {
			site.Fields = append(site.Fields, semanticValue(s, names[i], arg))
		} else if kind != "workflow" {
			site.Fields = append(site.Fields, semanticValue(s, "arg"+strconv.Itoa(i+1), arg))
		}
	}
	if kind == "workflow" {
		site.Nodes, site.Partial = flowNodes(s, call)
	}
	return site, true
}

// Reuse the selected build's compiler types and closure identities. No
// additional package loading, application execution, or plugin initialization.
func semanticAudit(sources []sourceFile) []SemanticSite {
	var result []SemanticSite
	spans := make(map[semanticSpan]int)
	for _, s := range sources {
		if s.generated || s.info == nil {
			continue
		}
		var walk func(string, ast.Node, map[*ast.FuncLit]string)
		walk = func(owner string, body ast.Node, ids map[*ast.FuncLit]string) {
			ast.Inspect(body, func(n ast.Node) bool {
				var site SemanticSite
				var ok bool
				switch x := n.(type) {
				case *ast.FuncLit:
					walk(ids[x], x.Body, ids)
					return false
				case *ast.CompositeLit:
					site, ok = semanticLiteral(s, x)
				case *ast.CallExpr:
					site, ok = semanticCall(s, x)
				}
				if ok {
					p := s.fset.PositionFor(n.Pos(), false)
					end := s.fset.PositionFor(n.End(), false)
					site.Owner, site.File, site.Line, site.Column = owner, s.rel, p.Line, p.Column
					site.ID = fmt.Sprintf("%s:%d:%d-%d:%d", s.rel, p.Line, p.Column, end.Line, end.Column)
					spans[semanticSpan{n.Pos(), n.End()}] = len(result)
					result = append(result, site)
				}
				return true
			})
		}
		for _, raw := range s.file.Decls {
			if decl, ok := raw.(*ast.FuncDecl); ok && decl.Body != nil {
				id, _, _ := functionIdentity(s, decl)
				walk(id, decl.Body, closureIDs(id, s.rel, decl.Body))
			}
		}
	}
	semanticEnrich(sources, result, spans)
	return result
}
