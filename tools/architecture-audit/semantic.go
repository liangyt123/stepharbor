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
	"time"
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
	Flow                        []SemanticFlow `json:",omitempty"`
}

type SemanticField struct {
	Name, Expression, Constant string
	Known, Truncated           bool
	Display                    string `json:",omitempty"`
}

type SemanticNode struct {
	Name, Kind, Handler string
	Line                int
	Next                []string
	NextKnown           bool
	Fields              []SemanticField
	Callback            string
	Callbacks           []SemanticCallback
}

type SemanticCallback struct {
	Name, Identity, Expression string
	Fields                     []SemanticField
	Flow                       []SemanticFlow `json:",omitempty"`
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
		if semanticType(s.info.TypeOf(expr)) == "time.Duration" {
			if ns, ok := constant.Int64Val(v); ok {
				f.Display = time.Duration(ns).String()
			}
		}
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

func flowStageCall(s sourceFile, expr ast.Expr) (stage, route *ast.CallExpr) {
	for {
		call, ok := ast.Unparen(expr).(*ast.CallExpr)
		if !ok {
			return nil, route
		}
		if semanticID(s, call) != frameworkModule+"/src/workflow.Stage.To" {
			return call, route
		}
		sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
		if !ok || s.info.Selections[sel] == nil || s.info.Selections[sel].Kind() != types.MethodVal {
			return nil, nil
		}
		if route == nil {
			route = call
		}
		expr = sel.X
	}
}

func flowNodes(s sourceFile, call *ast.CallExpr) ([]SemanticNode, bool) {
	var nodes []SemanticNode
	partial := call.Ellipsis.IsValid() || len(call.Args) < 5
	if len(call.Args) < 5 {
		return nodes, true
	}
	previousImplicit := false
	for _, arg := range call.Args[4:] {
		stage, route := flowStageCall(s, arg)
		if stage == nil || len(stage.Args) < 2 {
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
		if previousImplicit {
			nodes[len(nodes)-1].Next = []string{node.Name}
			nodes[len(nodes)-1].NextKnown = true
		}
		if route != nil {
			node.NextKnown = !route.Ellipsis.IsValid()
			if node.NextKnown {
				for _, arg := range route.Args {
					v := s.info.Types[arg].Value
					if v == nil || v.Kind() != constant.String {
						node.NextKnown = false
						break
					}
					node.Next = append(node.Next, constant.StringVal(v))
				}
			}
			partial = partial || !node.NextKnown
		}
		previousImplicit = route == nil
		nodes = append(nodes, node)
	}
	if previousImplicit && !call.Ellipsis.IsValid() {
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
		frameworkModule + "/src/service/wire.Descriptor",
		frameworkModule + "/plugins/retrieval.ScanConfig", frameworkModule + "/src/search.Limits", frameworkModule + "/src/dag.Limits",
		frameworkModule + ".Config", frameworkModule + "/src/worker.Config",
		frameworkModule + "/src/operation.Config", frameworkModule + "/src/batch.ProcessorConfig",
		frameworkModule + "/src/scheduler.ResourceConfig", frameworkModule + "/src/recovery.Policy":
		kind = "configuration"
	default:
		switch {
		case strings.HasPrefix(id, frameworkModule+"/plugins/cache.") || strings.HasPrefix(id, frameworkModule+"/plugins/cache/"):
			kind = "cache"
		case strings.HasPrefix(id, frameworkModule+"/plugins/storage/"):
			kind = "storage"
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
	case frameworkModule + "/plugins/workflow.NewRegistry":
		kind = "capability-registry"
	case frameworkModule + "/plugins/workflow.Registry.Register":
		kind, names = "capability-registration", []string{"Capability"}
	case frameworkModule + "/src/service.NewRegistry":
		kind = "service-registry"
	case frameworkModule + "/src/service.RegisterGraph":
		kind, names = "dynamic-dag-service", []string{"Registry", "Descriptor", "Handle", "Validate"}
	case frameworkModule + "/src/recovery.Policy.Decide":
		kind, names = "recovery", []string{"Attempt", "Cause", "Now"}
	case "net/http.ServeMux.Handle", "net/http.ServeMux.HandleFunc":
		kind, names = "http-route", []string{"Pattern", "Handler"}
	default:
		switch {
		case strings.HasPrefix(id, frameworkModule+"/plugins/cache.") || strings.HasPrefix(id, frameworkModule+"/plugins/cache/"):
			kind = "cache"
		case strings.HasPrefix(id, frameworkModule+"/plugins/storage/") ||
			id == frameworkModule+"/examples/internal/demoruntime.OpenSQLite" ||
			id == "github.com/libtnb/sqlite.Open" || id == "gorm.io/gorm.Open":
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
		case strings.HasPrefix(id, frameworkModule+"/examples/"):
			kind = "example-call"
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
type semanticSiteSpan struct {
	site SemanticSite
	span semanticSpan
}

func semanticDAGNodeSlice(t types.Type) bool {
	if t == nil {
		return false
	}
	t = types.Unalias(t)
	slice, ok := t.Underlying().(*types.Slice)
	return ok && semanticType(slice.Elem()) == frameworkModule+"/src/dag.Node"
}

func semanticNodeTemplate(s sourceFile, expr ast.Expr) (SemanticNode, bool) {
	if expr == nil || semanticType(s.info.TypeOf(expr)) != frameworkModule+"/src/dag.Node" {
		return SemanticNode{}, false
	}
	node := SemanticNode{Kind: "DAG node template"}
	lit, ok := ast.Unparen(expr).(*ast.CompositeLit)
	if !ok {
		node.Name = semanticValue(s, "Node", expr).Expression
		node.Handler = node.Name
		return node, true
	}
	node.Fields = semanticFields(s, lit)
	id := semanticValue(s, "ID", semanticField(lit, "ID"))
	node.Name = id.Expression
	if id.Known {
		node.Name = id.Constant
	}
	node.Next, node.NextKnown = semanticStrings(s, semanticField(lit, "DependsOn"))
	node.Handler = semanticValue(s, "Input", semanticField(lit, "Input")).Expression
	return node, true
}

// Describe source-level DAG construction rules without inventing concrete
// runtime nodes. Each site is a typed append into []dag.Node; its ID and
// DependsOn expressions, parameters and enclosing control flow remain visible.
func semanticDAGConstructions(s sourceFile, decl *ast.FuncDecl) []semanticSiteSpan {
	fn, ok := s.info.Defs[decl.Name].(*types.Func)
	if !ok || decl.Body == nil {
		return nil
	}
	sig, ok := fn.Type().(*types.Signature)
	if !ok || sig.Results().Len() == 0 || !semanticDAGNodeSlice(sig.Results().At(0).Type()) {
		return nil
	}
	builder := graphBuilder{}
	identity := builder.functionID(fn)
	qualifier := func(p *types.Package) string { return p.Path() }
	var parameters []SemanticField
	for i := 0; i < sig.Params().Len(); i++ {
		param := sig.Params().At(i)
		parameters = append(parameters, SemanticField{
			Name:       "Parameter[" + strconv.Itoa(i) + "]",
			Expression: param.Name() + " " + types.TypeString(param.Type(), qualifier),
		})
	}
	var controls []SemanticField
	recursiveVars := map[types.Object]bool{}
	ast.Inspect(decl.Body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.ValueSpec:
			for i, value := range x.Values {
				if _, ok := ast.Unparen(value).(*ast.FuncLit); ok && i < len(x.Names) {
					if obj := s.info.Defs[x.Names[i]]; obj != nil {
						recursiveVars[obj] = true
					}
				}
			}
		case *ast.AssignStmt:
			for i, value := range x.Rhs {
				if _, ok := ast.Unparen(value).(*ast.FuncLit); ok && i < len(x.Lhs) {
					if obj := originObject(s, x.Lhs[i]); obj != nil {
						recursiveVars[obj] = true
					}
				}
			}
		case *ast.RangeStmt:
			controls = append(controls, SemanticField{Name: "ControlFlow", Expression: "range " + semanticValue(s, "Range", x.X).Expression})
		case *ast.IfStmt:
			controls = append(controls, SemanticField{Name: "ControlFlow", Expression: "if " + semanticValue(s, "Condition", x.Cond).Expression})
		case *ast.ForStmt:
			controls = append(controls, SemanticField{Name: "ControlFlow", Expression: "for " + semanticValue(s, "Condition", x.Cond).Expression})
		case *ast.SwitchStmt:
			controls = append(controls, SemanticField{Name: "ControlFlow", Expression: "switch " + semanticValue(s, "Tag", x.Tag).Expression})
		}
		return true
	})
	var recursiveCalls []SemanticField
	ast.Inspect(decl.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		id, isIdent := ast.Unparen(call.Fun).(*ast.Ident)
		if (isIdent && recursiveVars[s.info.Uses[id]]) || semanticID(s, call) == identity {
			recursiveCalls = append(recursiveCalls, SemanticField{Name: "RecursiveClosureCall", Expression: semanticValue(s, "Call", call).Expression})
		}
		return true
	})
	var result []semanticSiteSpan
	ast.Inspect(decl.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		id, ok := ast.Unparen(call.Fun).(*ast.Ident)
		if !ok || id.Name != "append" || len(call.Args) < 2 || !semanticDAGNodeSlice(s.info.TypeOf(call.Args[0])) {
			return true
		}
		site := SemanticSite{Kind: "dag-construction", Identity: identity, Partial: call.Ellipsis.IsValid()}
		site.Fields = append(site.Fields,
			SemanticField{Name: "Builder", Expression: identity},
			SemanticField{Name: "ReturnType", Expression: types.TypeString(sig.Results().At(0).Type(), qualifier)},
			SemanticField{Name: "Accumulator", Expression: semanticValue(s, "Accumulator", call.Args[0]).Expression})
		site.Fields = append(site.Fields, parameters...)
		site.Fields = append(site.Fields, controls...)
		site.Fields = append(site.Fields, recursiveCalls...)
		for _, value := range call.Args[1:] {
			node, valid := semanticNodeTemplate(s, value)
			if !valid {
				site.Partial = true
				site.Nodes = append(site.Nodes, SemanticNode{
					Name: semanticValue(s, "DynamicNodeSource", value).Expression,
					Kind: "Dynamic DAG node source", Handler: semanticValue(s, "Expression", value).Expression,
				})
				continue
			}
			idKnown := false
			for _, field := range node.Fields {
				if field.Name == "ID" {
					idKnown = field.Known
					break
				}
			}
			site.Partial = site.Partial || !idKnown || !node.NextKnown
			site.Nodes = append(site.Nodes, node)
		}
		result = append(result, semanticSiteSpan{site: site, span: semanticSpan{call.Pos(), call.End()}})
		return true
	})
	return result
}

// semanticDefaults records framework-owned normalization assignments separately
// from application-supplied configuration literals. The allowlist is explicit:
// arbitrary assignments are never re-labelled as framework defaults.
func semanticDefaults(s sourceFile, decl *ast.FuncDecl) []semanticSiteSpan {
	fn, ok := s.info.Defs[decl.Name].(*types.Func)
	if !ok || decl.Body == nil {
		return nil
	}
	builder := graphBuilder{}
	identity := builder.functionID(fn)
	kind := ""
	switch {
	case strings.HasSuffix(identity, "/src/worker.applyWorkerDefaults"),
		strings.HasSuffix(identity, "/src/worker.normalizePersistenceConfig"),
		strings.HasSuffix(identity, "/src/workflow.validateSpecHeader"),
		strings.HasSuffix(identity, "/src/batch.ProcessorConfig.WithDefaults"),
		strings.HasSuffix(identity, "/src/recovery.Policy.Normalized"):
		kind = "framework-default"
	case strings.HasSuffix(identity, "/src/scheduler.ResourceConfig.Normalized"):
		kind = "framework-normalization"
	default:
		return nil
	}
	var result []semanticSiteSpan
	ast.Inspect(decl.Body, func(n ast.Node) bool {
		assign, ok := n.(*ast.AssignStmt)
		if !ok || len(assign.Lhs) == 0 || len(assign.Rhs) == 0 {
			return true
		}
		site := SemanticSite{Kind: kind, Identity: identity}
		for i, lhs := range assign.Lhs {
			rhs := assign.Rhs[min(i, len(assign.Rhs)-1)]
			site.Fields = append(site.Fields,
				semanticValue(s, "Target", lhs),
				semanticValue(s, "Value", rhs))
		}
		result = append(result, semanticSiteSpan{
			site: site, span: semanticSpan{assign.Pos(), assign.End()},
		})
		return true
	})
	return result
}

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
					if strings.HasPrefix(s.rel, "examples/") && !strings.HasSuffix(s.rel, "_test.go") {
						p := s.fset.PositionFor(x.Pos(), false)
						spans[semanticSpan{x.Pos(), x.End()}] = len(result)
						result = append(result, SemanticSite{
							Kind: "function-flow", Identity: ids[x], Owner: ids[x], File: s.rel,
							Line: p.Line, Column: p.Column,
							ID:   fmt.Sprintf("flow:%s:%d:%d", s.rel, p.Line, p.Column),
							Flow: semanticFlow(s, x.Body),
						})
					}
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
				for _, items := range [][]semanticSiteSpan{semanticDAGConstructions(s, decl), semanticDefaults(s, decl)} {
					for _, item := range items {
						p := s.fset.PositionFor(item.span.start, false)
						end := s.fset.PositionFor(item.span.end, false)
						item.site.Owner, item.site.File, item.site.Line, item.site.Column = id, s.rel, p.Line, p.Column
						item.site.ID = fmt.Sprintf("%s:%d:%d-%d:%d", s.rel, p.Line, p.Column, end.Line, end.Column)
						spans[item.span] = len(result)
						result = append(result, item.site)
					}
				}
				if strings.HasPrefix(s.rel, "examples/") && !strings.HasSuffix(s.rel, "_test.go") {
					p := s.fset.PositionFor(decl.Pos(), false)
					result = append(result, SemanticSite{
						Kind: "function-flow", Identity: id, Owner: id, File: s.rel,
						Line: p.Line, Column: p.Column,
						ID:   fmt.Sprintf("flow:%s:%d:%d", s.rel, p.Line, p.Column),
						Flow: semanticFlow(s, decl.Body),
					})
				}
				walk(id, decl.Body, closureIDs(id, s.rel, decl.Body))
			}
		}
	}
	semanticEnrich(sources, result, spans)
	return result
}
