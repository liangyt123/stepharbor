package main

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"sort"
)

type FunctionLocation struct {
	File string
	Line int
}

type FunctionNode struct {
	ID        string
	Package   string
	Name      string
	Kind      string
	Exported  bool
	Locations []FunctionLocation
}

type CallEdge struct {
	From       string
	To         string
	File       string
	Line       int
	Column     int
	Kind       string
	Confidence string
}

type UnresolvedCall struct {
	From         string
	Expression   string
	File         string
	Line         int
	Column       int
	Reason       string
	Candidates   []string
	FlowTargets  []string
	SSAMatched   bool
	SSATruncated bool
}

type FunctionStats struct {
	Functions       int
	TotalSites      int
	ResolvedCalls   int
	CandidateCalls  int
	UnresolvedCalls int
	ExternalCalls   int
	BuiltinCalls    int
	Conversions     int
}

type FunctionGraph struct {
	Execution    ExecutionReport
	Functions    []FunctionNode
	Calls        []CallEdge
	Candidates   []CallEdge
	Unresolved   []UnresolvedCall
	UntypedFiles []string
	Coverage     GraphCoverage
	Stats        FunctionStats
}

type callBody struct {
	source sourceFile
	id     string
	body   ast.Node
	ids    map[*ast.FuncLit]string
}

type graphBuilder struct {
	module  string
	graph   FunctionGraph
	nodes   map[string]FunctionNode
	objects map[*types.Func]string
	bodies  []callBody
	sites   map[token.Pos]int
}

func buildFunctionGraph(module string, sources []sourceFile, inventories ...MechanismReport) (FunctionGraph, error) {
	b := graphBuilder{
		module:  module,
		nodes:   make(map[string]FunctionNode),
		objects: make(map[*types.Func]string),
		sites:   make(map[token.Pos]int),
	}
	for _, source := range sources {
		b.graph.Coverage.ActiveFiles++
		if source.generated {
			b.graph.Coverage.GeneratedFiles++
			continue
		}
		if source.info == nil {
			b.graph.UntypedFiles = append(b.graph.UntypedFiles, source.rel)
		} else {
			b.graph.Coverage.TypedFiles++
		}
		b.declare(source)
	}
	for _, body := range b.bodies {
		b.scanBody(body)
	}
	if err := b.addSSAFlowEvidence(sources, inventories...); err != nil {
		return b.graph, err
	}
	for _, node := range b.nodes {
		b.graph.Functions = append(b.graph.Functions, node)
	}
	sort.Slice(b.graph.Functions, func(i, j int) bool {
		return b.graph.Functions[i].ID < b.graph.Functions[j].ID
	})
	sortCallEdges(b.graph.Calls)
	sortCallEdges(b.graph.Candidates)
	sort.Slice(b.graph.Unresolved, func(i, j int) bool {
		a, z := b.graph.Unresolved[i], b.graph.Unresolved[j]
		if a.File != z.File {
			return a.File < z.File
		}
		if a.Line != z.Line {
			return a.Line < z.Line
		}
		return a.Column < z.Column
	})
	b.graph.Stats.Functions = len(b.graph.Functions)
	b.graph.Stats.ResolvedCalls = len(b.graph.Calls)
	b.graph.Stats.CandidateCalls = len(b.graph.Candidates)
	b.graph.Stats.UnresolvedCalls = len(b.graph.Unresolved)
	b.graph.Coverage = summarizeCoverage(b.graph)
	return b.graph, validateFunctionGraph(b.graph)
}

func (b *graphBuilder) addNode(source sourceFile, id, name, kind string, exported bool, at ast.Node) {
	line := source.fset.PositionFor(at.Pos(), false).Line
	b.nodes[id] = FunctionNode{
		ID: id, Package: source.pkg, Name: name, Kind: kind, Exported: exported,
		Locations: []FunctionLocation{{File: source.rel, Line: line}},
	}
}

func (b *graphBuilder) registerObject(source sourceFile, name *ast.Ident, id string) {
	if source.info != nil {
		if fn, ok := source.info.Defs[name].(*types.Func); ok {
			b.objects[fn.Origin()] = id
		}
	}
}

func (b *graphBuilder) declare(source sourceFile) {
	initOrdinal := 0
	for _, raw := range source.file.Decls {
		switch d := raw.(type) {
		case *ast.FuncDecl:
			id, name, kind := functionIdentity(source, d)
			b.addNode(source, id, name, kind, d.Name.IsExported(), d)
			b.registerObject(source, d.Name, id)
			if d.Body != nil {
				b.addBody(source, id, d.Body)
			}
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					b.declareInterface(source, s)
				case *ast.ValueSpec:
					if len(s.Values) != 0 {
						initOrdinal++
						id := fmt.Sprintf("%s.<initializer@%s#%d>", source.pkg, source.rel, initOrdinal)
						b.addNode(source, id, "<initializer>", "initializer", false, s)
						b.addBody(source, id, s)
					}
				}
			}
		}
	}
}

func (b *graphBuilder) declareInterface(source sourceFile, spec *ast.TypeSpec) {
	iface, ok := spec.Type.(*ast.InterfaceType)
	if !ok {
		return
	}
	for _, field := range iface.Methods.List {
		for _, method := range field.Names {
			name := spec.Name.Name + "." + method.Name
			id := source.pkg + "." + name
			b.addNode(source, id, name, "interface-method", method.IsExported(), method)
			b.registerObject(source, method, id)
		}
	}
}

func (b *graphBuilder) addBody(source sourceFile, owner string, body ast.Node) {
	ids := closureIDs(owner, source.rel, body)
	b.bodies = append(b.bodies, callBody{source: source, id: owner, body: body, ids: ids})
	for literal, id := range ids {
		b.addNode(source, id, "<func-literal>", "closure", false, literal)
		b.bodies = append(b.bodies, callBody{source: source, id: id, body: literal.Body, ids: ids})
	}
}

func (b *graphBuilder) scanBody(body callBody) {
	ast.Inspect(body.body, func(node ast.Node) bool {
		if _, ok := node.(*ast.FuncLit); ok {
			return false
		}
		if call, ok := node.(*ast.CallExpr); ok {
			b.graph.Stats.TotalSites++
			b.classify(body, call)
		}
		return true
	})
}

func (b *graphBuilder) classify(body callBody, call *ast.CallExpr) {
	info := body.source.info
	if info == nil {
		b.unresolved(body, call, "missing type information for original source", "")
		return
	}
	if info.Types[call.Fun].IsType() {
		b.graph.Stats.Conversions++
		return
	}
	fun := instantiatedCallee(info, call.Fun)
	switch x := fun.(type) {
	case *ast.FuncLit:
		if id := body.ids[x]; id != "" {
			b.graph.Calls = append(b.graph.Calls, edgeAt(body, call, id, "closure", "typed"))
			return
		}
	case *ast.Ident:
		b.classifyObject(body, call, info.Uses[x], "direct")
		return
	case *ast.SelectorExpr:
		if selection := info.Selections[x]; selection != nil {
			if selection.Kind() == types.FieldVal {
				b.unresolved(body, call, "indirect function value", "")
				return
			}
			if types.IsInterface(selection.Recv()) || b.isInterfaceMethod(selection.Obj()) {
				target := ""
				if fn, ok := selection.Obj().(*types.Func); ok {
					target = b.functionID(fn)
				}
				b.unresolved(body, call, "dynamic interface dispatch", target)
				return
			}
			b.classifyObject(body, call, selection.Obj(), "method")
			return
		}
		b.classifyObject(body, call, info.Uses[x.Sel], "package-call")
		return
	}
	b.unresolved(body, call, "indirect function value", "")
}

// An index expression denotes a generic instantiation only when the compiler
// recorded an instance for its identifier; indexing a slice/map is indirect.
func instantiatedCallee(info *types.Info, expr ast.Expr) ast.Expr {
	expr = ast.Unparen(expr)
	var base ast.Expr
	switch x := expr.(type) {
	case *ast.IndexExpr:
		base = ast.Unparen(x.X)
	case *ast.IndexListExpr:
		base = ast.Unparen(x.X)
	default:
		return expr
	}
	var ident *ast.Ident
	switch x := base.(type) {
	case *ast.Ident:
		ident = x
	case *ast.SelectorExpr:
		ident = x.Sel
	}
	if ident != nil {
		if _, ok := info.Instances[ident]; ok {
			return base
		}
	}
	return expr
}

func (b *graphBuilder) classifyObject(body callBody, call *ast.CallExpr, obj types.Object, kind string) {
	switch x := obj.(type) {
	case *types.Builtin:
		b.graph.Stats.BuiltinCalls++
	case *types.Func:
		if x.Pkg() != nil && !withinModule(x.Pkg().Path(), b.module) {
			b.graph.Stats.ExternalCalls++
			return
		}
		id := b.functionID(x)
		if _, ok := b.nodes[id]; ok {
			b.graph.Calls = append(b.graph.Calls, edgeAt(body, call, id, kind, "typed"))
			return
		}
		b.unresolved(body, call, "internal declaration outside graph scope", "")
	case *types.Var:
		b.unresolved(body, call, "indirect function value", "")
	default:
		b.unresolved(body, call, "unclassified typed expression", "")
	}
}

// A concrete struct can promote an embedded interface's method. Its
// receiver at the call site is concrete, but the implementation is dynamic.
func (b *graphBuilder) isInterfaceMethod(obj types.Object) bool {
	fn, ok := obj.(*types.Func)
	if !ok {
		return false
	}
	if b.nodes[b.functionID(fn)].Kind == "interface-method" {
		return true
	}
	sig, ok := fn.Type().(*types.Signature)
	return ok && sig.Recv() != nil && types.IsInterface(sig.Recv().Type())
}

func (b *graphBuilder) functionID(fn *types.Func) string {
	fn = fn.Origin()
	if id := b.objects[fn]; id != "" {
		return id
	}
	if fn.Pkg() == nil {
		return ""
	}
	name := fn.Name()
	sig, ok := fn.Type().(*types.Signature)
	if ok && sig.Recv() != nil {
		receiver := types.Unalias(sig.Recv().Type())
		if pointer, ok := receiver.(*types.Pointer); ok {
			receiver = types.Unalias(pointer.Elem())
		}
		named, ok := receiver.(*types.Named)
		if !ok || named.Obj().Pkg() == nil {
			return ""
		}
		return named.Obj().Pkg().Path() + "." + named.Obj().Name() + "." + name
	}
	return fn.Pkg().Path() + "." + name
}

func edgeAt(body callBody, call *ast.CallExpr, target, kind, confidence string) CallEdge {
	pos := body.source.fset.PositionFor(call.Lparen, false)
	return CallEdge{From: body.id, To: target, File: body.source.rel,
		Line: pos.Line, Column: pos.Column, Kind: kind, Confidence: confidence}
}

func (b *graphBuilder) unresolved(body callBody, call *ast.CallExpr, reason, contract string) {
	pos := body.source.fset.PositionFor(call.Lparen, false)
	u := UnresolvedCall{From: body.id, Expression: expressionName(call.Fun),
		File: body.source.rel, Line: pos.Line, Column: pos.Column, Reason: reason}
	if node, ok := b.nodes[contract]; ok && node.Kind == "interface-method" {
		u.Candidates = []string{contract}
		b.graph.Candidates = append(b.graph.Candidates, edgeAt(body, call, contract, "interface-contract", "contract"))
	}
	if reason == "indirect function value" || reason == "dynamic interface dispatch" {
		b.sites[call.Lparen] = len(b.graph.Unresolved)
	}
	b.graph.Unresolved = append(b.graph.Unresolved, u)
}

func functionIdentity(source sourceFile, decl *ast.FuncDecl) (id, name, kind string) {
	pkg := source.pkg
	name = decl.Name.Name
	kind = "function"
	if decl.Recv == nil && name == "init" {
		ordinal := 0
		for _, raw := range source.file.Decls {
			if f, ok := raw.(*ast.FuncDecl); ok && f.Recv == nil && f.Name.Name == "init" {
				ordinal++
				if f == decl {
					break
				}
			}
		}
		return fmt.Sprintf("%s.init@%s#%d", pkg, source.rel, ordinal), name, "init"
	}
	if decl.Recv != nil && len(decl.Recv.List) > 0 {
		receiver := receiverName(decl.Recv.List[0].Type)
		name = receiver + "." + name
		kind = "method"
	}
	return pkg + "." + name, name, kind
}

// closureIDs assigns lexical ordinals within a declaration, independent of
// comments, whitespace and line-number changes.
func closureIDs(owner, file string, body ast.Node) map[*ast.FuncLit]string {
	ids := map[*ast.FuncLit]string{}
	ast.Inspect(body, func(node ast.Node) bool {
		if literal, ok := node.(*ast.FuncLit); ok {
			ids[literal] = fmt.Sprintf("%s.<func-literal#%d@%s>", owner, len(ids)+1, file)
		}
		return true
	})
	return ids
}

func expressionName(expr ast.Expr) string {
	switch x := ast.Unparen(expr).(type) {
	case *ast.Ident:
		return x.Name
	case *ast.SelectorExpr:
		return expressionName(x.X) + "." + x.Sel.Name
	case *ast.IndexExpr, *ast.IndexListExpr:
		return "<indexed-or-instantiated>"
	case *ast.FuncLit:
		return "<func-literal>"
	default:
		return fmt.Sprintf("%T", expr)
	}
}

func sortCallEdges(edges []CallEdge) {
	sort.Slice(edges, func(i, j int) bool {
		a, b := edges[i], edges[j]
		if a.From != b.From {
			return a.From < b.From
		}
		if a.To != b.To {
			return a.To < b.To
		}
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Column < b.Column
	})
}

// A candidate is evidence attached to an unresolved site, never another
// resolved call. Enforce the partition and all graph references.
func validateFunctionGraph(g FunctionGraph) error {
	nodes := make(map[string]FunctionNode, len(g.Functions))
	for _, node := range g.Functions {
		if node.ID == "" || nodes[node.ID].ID != "" || len(node.Locations) != 1 ||
			node.Locations[0].File == "" || node.Locations[0].Line <= 0 {
			return fmt.Errorf("audit: invalid function identity %q", node.ID)
		}
		nodes[node.ID] = node
	}
	site := func(from, file string, line, column int) string {
		return fmt.Sprintf("%s|%s:%d:%d", from, file, line, column)
	}
	valid := func(from, file string, line, column int) bool {
		node, ok := nodes[from]
		return ok && node.Locations[0].File == file && line >= node.Locations[0].Line && column > 0
	}
	seen := map[string]bool{}
	contracts := map[string]bool{}
	for _, edge := range g.Calls {
		key := site(edge.From, edge.File, edge.Line, edge.Column)
		if !valid(edge.From, edge.File, edge.Line, edge.Column) || nodes[edge.To].ID == "" || seen[key] || edge.Confidence != "typed" {
			return fmt.Errorf("audit: invalid resolved edge %+v", edge)
		}
		seen[key] = true
	}
	for _, call := range g.Unresolved {
		key := site(call.From, call.File, call.Line, call.Column)
		if !valid(call.From, call.File, call.Line, call.Column) || seen[key] || call.Reason == "" {
			return fmt.Errorf("audit: invalid unresolved site %+v", call)
		}
		seen[key] = true
		if (len(call.FlowTargets) > 0 || call.SSATruncated) && !call.SSAMatched {
			return fmt.Errorf("audit: SSA target without matched instruction")
		}
		for i, target := range call.FlowTargets {
			if nodes[target].ID == "" || nodes[target].Kind == "interface-method" ||
				(i > 0 && call.FlowTargets[i-1] >= target) ||
				(call.Reason != "indirect function value" && call.Reason != "dynamic interface dispatch") {
				return fmt.Errorf("audit: invalid SSA flow target %q", target)
			}
		}
		for _, target := range call.Candidates {
			if nodes[target].Kind != "interface-method" || contracts[key+"|"+target] {
				return fmt.Errorf("audit: invalid interface contract %q", target)
			}
			contracts[key+"|"+target] = true
		}
	}
	for _, edge := range g.Candidates {
		key := site(edge.From, edge.File, edge.Line, edge.Column) + "|" + edge.To
		if !contracts[key] || edge.Kind != "interface-contract" || edge.Confidence != "contract" {
			return fmt.Errorf("audit: orphan candidate %+v", edge)
		}
		delete(contracts, key)
	}
	if len(contracts) != 0 {
		return fmt.Errorf("audit: missing candidate evidence")
	}
	s := g.Stats
	if s.ExternalCalls < 0 || s.BuiltinCalls < 0 || s.Conversions < 0 ||
		s.Functions != len(g.Functions) || s.ResolvedCalls != len(g.Calls) ||
		s.UnresolvedCalls != len(g.Unresolved) || s.CandidateCalls != len(g.Candidates) ||
		s.TotalSites != s.ResolvedCalls+s.UnresolvedCalls+s.ExternalCalls+s.BuiltinCalls+s.Conversions {
		return fmt.Errorf("audit: inconsistent call accounting: %+v", s)
	}
	return nil
}

func scanFunctionGraph(root, module string) (FunctionGraph, error) {
	sources, _, err := loadSourceFiles(root, module, true)
	if err != nil {
		return FunctionGraph{}, err
	}
	return buildFunctionGraph(module, sources)
}
