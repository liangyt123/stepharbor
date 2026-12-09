package main

import (
	"go/ast"
	"go/token"
	"go/types"
	"sort"
	"strings"
)

// Links are bounded, context-insensitive source origins. They are not
// guaranteed runtime instance identities or proof that a branch executes.
type SemanticLink struct {
	Role, Target, Identity, File string
	Line, Column                 int
}

type semanticSpan struct {
	start, end token.Pos
}

type originValue struct {
	source sourceFile
	expr   ast.Expr
	index  int
}

type functionSource struct {
	source sourceFile
	decl   *ast.FuncDecl
}

type originIndex struct {
	values    map[types.Object][]originValue
	params    map[types.Object][]originValue
	returns   map[*types.Func]map[int][]originValue
	functions map[*types.Func]functionSource
	sites     map[semanticSpan]int
	result    []SemanticSite
}

func originObject(s sourceFile, expr ast.Expr) types.Object {
	id, ok := ast.Unparen(expr).(*ast.Ident)
	if !ok {
		return nil
	}
	if obj := s.info.Defs[id]; obj != nil {
		return obj
	}
	return s.info.Uses[id]
}

// Record direct assignments, tuple assignments and explicit returns.
// No execution, pointer analysis or guesses based on identifier spelling.
func (o *originIndex) assignments(s sourceFile, lhs, rhs []ast.Expr) {
	for i, left := range lhs {
		obj := originObject(s, left)
		if obj == nil {
			continue
		}
		if len(lhs) == len(rhs) {
			o.values[obj] = append(o.values[obj], originValue{s, rhs[i], 0})
		} else if len(rhs) == 1 {
			o.values[obj] = append(o.values[obj], originValue{s, rhs[0], i})
		}
	}
}

func (o *originIndex) indexSource(s sourceFile) {
	ast.Inspect(s.file, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.AssignStmt:
			if x.Tok == token.DEFINE || x.Tok == token.ASSIGN {
				o.assignments(s, x.Lhs, x.Rhs)
			}
		case *ast.ValueSpec:
			var lhs []ast.Expr
			for _, name := range x.Names {
				lhs = append(lhs, name)
			}
			o.assignments(s, lhs, x.Values)
		case *ast.CallExpr:
			fn := mechanismCallee(s.info, x)
			if fn == nil {
				break
			}
			sig, ok := fn.Type().(*types.Signature)
			if !ok {
				break
			}
			for i, arg := range x.Args {
				if sig.Params().Len() == 0 {
					break
				}
				paramIndex := i
				if sig.Variadic() && paramIndex >= sig.Params().Len()-1 {
					paramIndex = sig.Params().Len() - 1
				}
				if paramIndex < sig.Params().Len() {
					param := sig.Params().At(paramIndex)
					o.params[param] = append(o.params[param], originValue{s, arg, 0})
				}
			}
		}
		return true
	})
	for _, raw := range s.file.Decls {
		d, ok := raw.(*ast.FuncDecl)
		if !ok || d.Body == nil {
			continue
		}
		fn, ok := s.info.Defs[d.Name].(*types.Func)
		if !ok {
			continue
		}
		o.functions[fn.Origin()] = functionSource{source: s, decl: d}
		rows := make(map[int][]originValue)
		ast.Inspect(d.Body, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.FuncLit:
				return false
			case *ast.ReturnStmt:
				for i, expr := range x.Results {
					rows[i] = append(rows[i], originValue{s, expr, 0})
				}
				// Forwarding a tuple through a single call.
				if len(x.Results) == 1 {
					if tuple, ok := s.info.TypeOf(x.Results[0]).(*types.Tuple); ok {
						for i := 1; i < tuple.Len(); i++ {
							rows[i] = append(rows[i], originValue{s, x.Results[0], i})
						}
					}
				}
			}
			return true
		})
		o.returns[fn.Origin()] = rows
	}
}

func (o *originIndex) links(role string, start originValue) []SemanticLink {
	type visit struct {
		pos   token.Pos
		index int
	}
	seen := map[visit]bool{}
	found := map[int]bool{}
	pending := []originValue{start}
	for len(pending) > 0 && len(seen) < 128 {
		v := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if v.expr == nil {
			continue
		}
		expr := ast.Unparen(v.expr)
		key := visit{expr.Pos(), v.index}
		if seen[key] {
			continue
		}
		seen[key] = true
		if site, ok := o.sites[semanticSpan{expr.Pos(), expr.End()}]; ok && v.index == 0 {
			found[site] = true
			// Keep traversing direct calls after recording the call site: the
			// callee's return expression may contain the declaration that
			// actually supplies this value (e.g. Limits or a dynamic DAG builder).
			if _, isCall := expr.(*ast.CallExpr); !isCall {
				continue
			}
		}
		switch x := expr.(type) {
		case *ast.Ident:
			obj := originObject(v.source, x)
			pending = append(pending, o.values[obj]...)
			pending = append(pending, o.params[obj]...)
		case *ast.CallExpr:
			if semanticID(v.source, x) == frameworkModule+"/src/workflow.Build" && len(x.Args) == 1 && v.index == 0 {
				pending = append(pending, originValue{v.source, x.Args[0], 0})
			} else if fn := mechanismCallee(v.source.info, x); fn != nil {
				pending = append(pending, o.returns[fn.Origin()][v.index]...)
			}
		case *ast.UnaryExpr:
			if x.Op == token.AND {
				pending = append(pending, originValue{v.source, x.X, v.index})
			}
		}
	}
	var links []SemanticLink
	for i := range found {
		s := o.result[i]
		links = append(links, SemanticLink{role, s.ID, s.Identity, s.File, s.Line, s.Column})
	}
	sort.Slice(links, func(i, j int) bool {
		a, b := links[i], links[j]
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		if a.Column != b.Column {
			return a.Column < b.Column
		}
		return a.Target < b.Target
	})
	return links
}

func semanticDAGBatch(s sourceFile, lit *ast.CompositeLit) SemanticSite {
	site := SemanticSite{Kind: "dag-batch", Identity: frameworkModule + "/src/dag.Node[]"}
	for _, elt := range lit.Elts {
		node, ok := ast.Unparen(elt).(*ast.CompositeLit)
		if !ok {
			site.Partial = true
			continue
		}
		id := semanticValue(s, "ID", semanticField(node, "ID"))
		if !id.Known {
			site.Partial = true
			continue
		}
		parents, known := semanticStrings(s, semanticField(node, "DependsOn"))
		site.Nodes = append(site.Nodes, SemanticNode{
			Name: id.Constant, Kind: "DAG node", Line: s.fset.PositionFor(node.Pos(), false).Line,
			Next: parents, NextKnown: known, Fields: semanticFields(s, node),
		})
		site.Partial = site.Partial || !known
	}
	return site
}

func callbackIdentity(s sourceFile, expr ast.Expr, ids map[*ast.FuncLit]string) string {
	if expr == nil {
		return ""
	}
	var obj types.Object
	switch x := ast.Unparen(expr).(type) {
	case *ast.FuncLit:
		return ids[x]
	case *ast.Ident:
		obj = s.info.Uses[x]
	case *ast.SelectorExpr:
		if sel := s.info.Selections[x]; sel != nil {
			obj = sel.Obj()
		} else {
			obj = s.info.Uses[x.Sel]
		}
	}
	if fn, ok := obj.(*types.Func); ok {
		b := graphBuilder{}
		return b.functionID(fn)
	}
	return ""
}

// semanticCallbackFields preserves callback-local control flow and state
// transitions. It is source evidence only; it does not claim branch feasibility.
func semanticCallbackFields(s sourceFile, expr ast.Expr) []SemanticField {
	lit, ok := ast.Unparen(expr).(*ast.FuncLit)
	if !ok || lit.Body == nil {
		return nil
	}
	var fields []SemanticField
	ast.Inspect(lit.Body, func(n ast.Node) bool {
		// Nested closures are independent callbacks; do not attribute their
		// branches or mutations to the enclosing callback.
		if _, ok := n.(*ast.FuncLit); ok {
			return false
		}
		switch x := n.(type) {
		case *ast.IfStmt:
			fields = append(fields, SemanticField{Name: "ControlFlow", Expression: "if " + semanticValue(s, "Condition", x.Cond).Expression})
		case *ast.ForStmt:
			fields = append(fields, SemanticField{Name: "ControlFlow", Expression: "for " + semanticValue(s, "Condition", x.Cond).Expression})
		case *ast.RangeStmt:
			fields = append(fields, SemanticField{Name: "ControlFlow", Expression: "range " + semanticValue(s, "Range", x.X).Expression})
		case *ast.SwitchStmt:
			fields = append(fields, SemanticField{Name: "ControlFlow", Expression: "switch " + semanticValue(s, "Tag", x.Tag).Expression})
		case *ast.IncDecStmt:
			fields = append(fields, SemanticField{Name: "StateMutation", Expression: semanticValue(s, "Mutation", x.X).Expression + " " + x.Tok.String()})
		case *ast.AssignStmt:
			for i, lhs := range x.Lhs {
				if len(x.Rhs) == 0 {
					continue
				}
				rhs := x.Rhs[min(i, len(x.Rhs)-1)]
				fields = append(fields, SemanticField{Name: "StateMutation",
					Expression: semanticValue(s, "Target", lhs).Expression + " " + x.Tok.String() + " " + semanticValue(s, "Value", rhs).Expression})
			}
		case *ast.ReturnStmt:
			for _, result := range x.Results {
				fields = append(fields, semanticValue(s, "Return", result))
			}
		}
		return true
	})
	return fields
}

// semanticFunctionFields summarizes a directly called example helper. It
// records source predicates, state changes, constants, cleanup and returns;
// it does not claim that a branch was executed or that a side effect succeeded.
func semanticFunctionFields(s sourceFile, body ast.Node) []SemanticField {
	var fields []SemanticField
	add := func(name, expression string) {
		if expression != "" && len(fields) < 64 {
			fields = append(fields, SemanticField{Name: "Callee." + name, Expression: expression})
		}
	}
	ast.Inspect(body, func(n ast.Node) bool {
		if _, ok := n.(*ast.FuncLit); ok {
			return false
		}
		switch x := n.(type) {
		case *ast.IfStmt:
			add("ControlFlow", "if "+semanticValue(s, "Condition", x.Cond).Expression)
		case *ast.ForStmt:
			add("ControlFlow", "for "+semanticValue(s, "Condition", x.Cond).Expression)
		case *ast.RangeStmt:
			add("ControlFlow", "range "+semanticValue(s, "Range", x.X).Expression)
		case *ast.SwitchStmt:
			add("ControlFlow", "switch "+semanticValue(s, "Tag", x.Tag).Expression)
		case *ast.IncDecStmt:
			add("StateMutation", semanticValue(s, "Target", x.X).Expression+" "+x.Tok.String())
		case *ast.AssignStmt:
			for i, lhs := range x.Lhs {
				if len(x.Rhs) == 0 {
					continue
				}
				rhs := x.Rhs[min(i, len(x.Rhs)-1)]
				add("StateMutation", semanticValue(s, "Target", lhs).Expression+" "+x.Tok.String()+" "+semanticValue(s, "Value", rhs).Expression)
			}
		case *ast.ReturnStmt:
			for _, result := range x.Results {
				add("Return", semanticValue(s, "Return", result).Expression)
			}
		case *ast.ValueSpec:
			for i, name := range x.Names {
				if i < len(x.Values) {
					add("Value", semanticValue(s, "Name", name).Expression+" = "+semanticValue(s, "Value", x.Values[i]).Expression)
				}
			}
		case *ast.DeferStmt:
			add("Cleanup", semanticValue(s, "Defer", x.Call).Expression)
		}
		return true
	})
	if len(fields) == 64 {
		fields[63].Truncated = true
	}
	return fields
}

func (o *originIndex) enrich(s sourceFile, n ast.Node, site *SemanticSite, ids map[*ast.FuncLit]string) {
	link := func(role string, expr ast.Expr) {
		site.Links = append(site.Links, o.links(role, originValue{s, expr, 0})...)
	}
	switch x := n.(type) {
	case *ast.CallExpr:
		for _, arg := range x.Args {
			if t := s.info.TypeOf(arg); t == nil {
				continue
			} else if _, ok := t.Underlying().(*types.Signature); !ok {
				continue
			}
			for _, candidate := range o.links("CallbackArgument", originValue{s, arg, 0}) {
				for _, target := range o.result {
					if target.ID == candidate.Target && target.Kind == "function-flow" {
						site.Links = append(site.Links, candidate)
						break
					}
				}
			}
		}
		if site.Kind == "example-call" && strings.Contains(site.Owner, "<func-literal#") {
			if fn := mechanismCallee(s.info, x); fn != nil {
				if callee, ok := o.functions[fn.Origin()]; ok && callee.decl.Body != nil {
					site.Fields = append(site.Fields, semanticFunctionFields(callee.source, callee.decl.Body)...)
				}
			}
		}
		for i, field := range site.Fields {
			if i >= len(x.Args) {
				break
			}
			switch field.Name {
			case "Child", "Strategy", "Limits", "Plan", "Config", "App", "Nodes", "Registry", "Capability", "Descriptor", "Handle":
				link(field.Name, x.Args[i])
			}
		}
		if sel, ok := ast.Unparen(x.Fun).(*ast.SelectorExpr); ok && (site.Kind == "cache" || site.Kind == "worker" || site.Kind == "dag-operation" || site.Kind == "capability-registration") {
			link("Receiver", sel.X)
		}
		if site.Identity == frameworkModule+"/src/workflow.Flow" && len(x.Args) >= 4 {
			for i := range site.Nodes {
				if i+4 >= len(x.Args) {
					break
				}
				if stage, ok := ast.Unparen(x.Args[i+4]).(*ast.CallExpr); ok && len(stage.Args) > 1 {
					handler := stage.Args[1]
					if site.Nodes[i].Kind == "Await" {
						if async, ok := ast.Unparen(handler).(*ast.CompositeLit); ok && semanticType(s.info.TypeOf(async)) == frameworkModule+"/src/workflow.Async" {
							if timeout := semanticField(async, "Timeout"); timeout != nil {
								site.Nodes[i].Fields = append(site.Nodes[i].Fields, semanticValue(s, "Async.Timeout", timeout))
							}
							for _, name := range []string{"Start", "OnEvent", "OnTimeout", "EventKey"} {
								if fn := semanticField(async, name); fn != nil {
									site.Nodes[i].Callbacks = append(site.Nodes[i].Callbacks, SemanticCallback{
										Name: name, Identity: callbackIdentity(s, fn, ids),
										Expression: semanticValue(s, name, fn).Expression,
										Fields:     semanticCallbackFields(s, fn),
										Flow:       semanticCallbackFlow(s, fn),
									})
								}
							}
							continue
						}
					}
					identity := callbackIdentity(s, handler, ids)
					fields := semanticCallbackFields(s, handler)
					site.Nodes[i].Callback = identity
					site.Nodes[i].Fields = append(site.Nodes[i].Fields, fields...)
					site.Nodes[i].Callbacks = append(site.Nodes[i].Callbacks, SemanticCallback{
						Name:       "Run",
						Identity:   identity,
						Expression: semanticValue(s, "Run", handler).Expression,
						Fields:     fields,
						Flow:       semanticCallbackFlow(s, handler),
					})
				}
			}
		}
	case *ast.CompositeLit:
		for _, name := range []string{"Storage", "Codec", "RecordCodec", "Batch", "Resources", "Recovery"} {
			if expr := semanticField(x, name); expr != nil {
				link(name, expr)
			}
		}
		if site.Kind == "search-strategy" {
			for _, name := range []string{"Generate", "Update", "Stop"} {
				if handler := semanticField(x, name); handler != nil {
					site.Nodes = append(site.Nodes, SemanticNode{Name: name, Kind: "Search callback",
						Line:    s.fset.PositionFor(handler.Pos(), false).Line,
						Handler: semanticValue(s, name, handler).Expression, Callback: callbackIdentity(s, handler, ids),
						Fields: semanticCallbackFields(s, handler)})
				}
			}
		}
		if site.Identity != frameworkModule+"/src/workflow.Spec" {
			return
		}
		if steps, ok := semanticField(x, "Steps").(*ast.CompositeLit); ok {
			for _, elt := range steps.Elts {
				kv, ok := elt.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				key := semanticValue(s, "Name", kv.Key)
				step, ok := kv.Value.(*ast.CompositeLit)
				if !ok || !key.Known {
					continue
				}
				for i := range site.Nodes {
					if site.Nodes[i].Name == key.Constant {
						if run := semanticField(step, "Run"); run != nil {
							identity := callbackIdentity(s, run, ids)
							fields := semanticCallbackFields(s, run)
							site.Nodes[i].Callback = identity
							site.Nodes[i].Fields = append(site.Nodes[i].Fields, fields...)
							site.Nodes[i].Callbacks = append(site.Nodes[i].Callbacks, SemanticCallback{
								Name:       "Run",
								Identity:   identity,
								Expression: semanticValue(s, "Run", run).Expression,
								Fields:     fields,
								Flow:       semanticCallbackFlow(s, run),
							})
						}
						asyncExpr := ast.Unparen(semanticField(step, "Async"))
						if address, ok := asyncExpr.(*ast.UnaryExpr); ok && address.Op == token.AND {
							asyncExpr = ast.Unparen(address.X)
						}
						if async, ok := asyncExpr.(*ast.CompositeLit); ok {
							if timeout := semanticField(async, "Timeout"); timeout != nil {
								site.Nodes[i].Fields = append(site.Nodes[i].Fields, semanticValue(s, "Async.Timeout", timeout))
							}
							for _, name := range []string{"Start", "OnEvent", "OnTimeout", "EventKey"} {
								handler := semanticField(async, name)
								if handler == nil {
									continue
								}
								site.Nodes[i].Callbacks = append(site.Nodes[i].Callbacks, SemanticCallback{
									Name: name, Identity: callbackIdentity(s, handler, ids),
									Expression: semanticValue(s, name, handler).Expression,
									Fields:     semanticCallbackFields(s, handler),
									Flow:       semanticCallbackFlow(s, handler),
								})
							}
						}
					}
				}
			}
		}
	}
}

func semanticRegistryLinks(result []SemanticSite) {
	registrations := map[string][]SemanticLink{}
	for _, site := range result {
		if site.Kind != "capability-registration" {
			continue
		}
		for _, link := range site.Links {
			if link.Role == "Receiver" {
				registrations[link.Target] = append(registrations[link.Target], SemanticLink{
					Role: "RegisteredCapability", Target: site.ID, Identity: site.Identity,
					File: site.File, Line: site.Line, Column: site.Column,
				})
			}
		}
	}
	for i := range result {
		if result[i].Kind != "definition-binding" {
			continue
		}
		var extra []SemanticLink
		for _, link := range result[i].Links {
			if link.Role == "Registry" {
				extra = append(extra, registrations[link.Target]...)
			}
		}
		result[i].Links = append(result[i].Links, extra...)
		sort.Slice(result[i].Links, func(a, b int) bool {
			x, y := result[i].Links[a], result[i].Links[b]
			if x.Role != y.Role {
				return x.Role < y.Role
			}
			if x.Identity != y.Identity {
				return x.Identity < y.Identity
			}
			if x.File != y.File {
				return x.File < y.File
			}
			if x.Line != y.Line {
				return x.Line < y.Line
			}
			return x.Target < y.Target
		})
	}
}

func semanticEnrich(sources []sourceFile, result []SemanticSite, spans map[semanticSpan]int) {
	o := originIndex{
		values:    make(map[types.Object][]originValue),
		params:    make(map[types.Object][]originValue),
		returns:   make(map[*types.Func]map[int][]originValue),
		functions: make(map[*types.Func]functionSource),
		sites:     spans,
		result:    result,
	}
	for _, s := range sources {
		if s.info != nil && !s.generated {
			o.indexSource(s)
		}
	}
	for _, s := range sources {
		if s.info == nil || s.generated {
			continue
		}
		for _, raw := range s.file.Decls {
			d, ok := raw.(*ast.FuncDecl)
			if !ok || d.Body == nil {
				continue
			}
			owner, _, _ := functionIdentity(s, d)
			ids := closureIDs(owner, s.rel, d.Body)
			ast.Inspect(d.Body, func(n ast.Node) bool {
				switch n.(type) {
				case *ast.CallExpr, *ast.CompositeLit:
					if i, ok := o.sites[semanticSpan{n.Pos(), n.End()}]; ok {
						o.enrich(s, n, &result[i], ids)
					}
				}
				return true
			})
		}
	}
	semanticRegistryLinks(result)
}
