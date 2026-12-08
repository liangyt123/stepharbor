package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type sourceFile struct {
	rel     string
	pkg     string
	file    *ast.File
	fset    *token.FileSet
	aliases map[string]string
}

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
	Kind       string
	Confidence string
}

type UnresolvedCall struct {
	From       string
	Expression string
	File       string
	Line       int
	Reason     string
	Candidates []string
}

type FunctionStats struct {
	Functions       int
	ResolvedCalls   int
	CandidateCalls  int
	UnresolvedCalls int
	ExternalCalls   int
}

type FunctionGraph struct {
	Functions  []FunctionNode
	Calls      []CallEdge
	Candidates []CallEdge
	Unresolved []UnresolvedCall
	Stats      FunctionStats
}

type functionDecl struct {
	source sourceFile
	decl   *ast.FuncDecl
	id     string
}

func loadSourceFiles(root, module string) ([]sourceFile, error) {
	fset := token.NewFileSet()
	sources := make([]sourceFile, 0)

	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if path != root && (strings.HasPrefix(entry.Name(), ".") ||
				entry.Name() == "vendor" || entry.Name() == "testdata") {
				return filepath.SkipDir
			}
			if path != root {
				if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 ||
			!strings.HasSuffix(path, ".go") ||
			strings.HasSuffix(path, "_test.go") {
			return nil
		}

		file, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
		if err != nil {
			return err
		}
		if ast.IsGenerated(file) {
			return nil
		}

		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		pkg := module
		dir := filepath.ToSlash(filepath.Dir(rel))
		if dir != "." {
			pkg += "/" + dir
		}
		sources = append(sources, sourceFile{
			rel:  rel,
			pkg:  pkg,
			file: file,
			fset: fset,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return sources, nil
}

func buildFunctionGraph(module string, sources []sourceFile) FunctionGraph {
	graph := FunctionGraph{
		Functions:  make([]FunctionNode, 0),
		Calls:      make([]CallEdge, 0),
		Candidates: make([]CallEdge, 0),
		Unresolved: make([]UnresolvedCall, 0),
	}

	packageNames := map[string]string{}
	functionByName := map[string]map[string]string{}
	packageValues := map[string]map[string]bool{}
	methodByName := map[string]map[string]bool{}
	nodes := map[string]*FunctionNode{}
	declarations := make([]functionDecl, 0)

	addNode := func(id, pkg, name, kind string, exported bool, location FunctionLocation) {
		node := nodes[id]
		if node == nil {
			node = &FunctionNode{
				ID:       id,
				Package:  pkg,
				Name:     name,
				Kind:     kind,
				Exported: exported,
			}
			nodes[id] = node
		}
		for _, existing := range node.Locations {
			if existing == location {
				return
			}
		}
		node.Locations = append(node.Locations, location)
	}

	addMethod := func(name, id string) {
		if methodByName[name] == nil {
			methodByName[name] = map[string]bool{}
		}
		methodByName[name][id] = true
	}

	for _, source := range sources {
		packageNames[source.pkg] = source.file.Name.Name
		if functionByName[source.pkg] == nil {
			functionByName[source.pkg] = map[string]string{}
		}
		if packageValues[source.pkg] == nil {
			packageValues[source.pkg] = map[string]bool{}
		}
	}

	for i := range sources {
		source := &sources[i]
		source.aliases = importAliases(source.file, packageNames)

		for _, decl := range source.file.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				id, name, kind := functionIdentity(*source, d)
				line := source.fset.PositionFor(d.Pos(), false).Line
				addNode(id, source.pkg, name, kind, d.Name.IsExported(), FunctionLocation{
					File: source.rel,
					Line: line,
				})
				if d.Recv == nil {
					if d.Name.Name != "init" {
						functionByName[source.pkg][d.Name.Name] = id
					}
				} else {
					addMethod(d.Name.Name, id)
				}
				declarations = append(declarations, functionDecl{
					source: *source,
					decl:   d,
					id:     id,
				})

			case *ast.GenDecl:
				if d.Tok == token.VAR {
					for _, spec := range d.Specs {
						if values, ok := spec.(*ast.ValueSpec); ok {
							for _, name := range values.Names {
								packageValues[source.pkg][name.Name] = true
							}
						}
					}
				}
				for _, spec := range d.Specs {
					typeSpec, ok := spec.(*ast.TypeSpec)
					if !ok {
						continue
					}
					iface, ok := typeSpec.Type.(*ast.InterfaceType)
					if !ok {
						continue
					}
					for _, field := range iface.Methods.List {
						for _, method := range field.Names {
							id := source.pkg + "." + typeSpec.Name.Name + "." + method.Name
							line := source.fset.PositionFor(method.Pos(), false).Line
							addNode(id, source.pkg, typeSpec.Name.Name+"."+method.Name,
								"interface-method", method.IsExported(), FunctionLocation{
									File: source.rel,
									Line: line,
								})
							addMethod(method.Name, id)
						}
					}
				}
			}
		}
	}

	for _, declaration := range declarations {
		if declaration.decl.Body == nil {
			continue
		}
		ids := closureIDs(declaration.id, declaration.source.rel, declaration.decl.Body)
		locals := localBindings(declaration.decl.Recv, declaration.decl.Type.Params,
			declaration.decl.Type.Results, declaration.decl.Body)
		locals = appendFieldBindings(locals, declaration.decl.Type.TypeParams, declaration.decl.Body.Pos(), declaration.decl.Body.End())
		scanFunctionBody(&graph, module, declaration.id, declaration.source,
			declaration.decl.Body, locals, functionByName, packageValues, methodByName)

		var scanLiterals func(ast.Node, []localBinding)
		scanLiterals = func(node ast.Node, parentLocals []localBinding) {
			collectFunctionLiterals(node, func(literal *ast.FuncLit) {
				position := declaration.source.fset.PositionFor(literal.Pos(), false)
				id := ids[literal]
				addNode(id, declaration.source.pkg, "<func-literal>", "closure", false,
					FunctionLocation{File: declaration.source.rel, Line: position.Line})
				literalLocals := append(visibleBindings(parentLocals, literal.Pos()),
					localBindings(nil, literal.Type.Params, literal.Type.Results, literal.Body)...)
				scanFunctionBody(&graph, module, id, declaration.source, literal.Body,
					literalLocals, functionByName, packageValues, methodByName)
				scanLiterals(literal.Body, literalLocals)
			})
		}
		scanLiterals(declaration.decl.Body, locals)
	}

	for _, node := range nodes {
		sort.Slice(node.Locations, func(i, j int) bool {
			if node.Locations[i].File != node.Locations[j].File {
				return node.Locations[i].File < node.Locations[j].File
			}
			return node.Locations[i].Line < node.Locations[j].Line
		})
		graph.Functions = append(graph.Functions, *node)
	}
	sort.Slice(graph.Functions, func(i, j int) bool {
		return graph.Functions[i].ID < graph.Functions[j].ID
	})
	sortCallEdges(graph.Calls)
	sortCallEdges(graph.Candidates)
	sort.Slice(graph.Unresolved, func(i, j int) bool {
		a, b := graph.Unresolved[i], graph.Unresolved[j]
		if a.From != b.From {
			return a.From < b.From
		}
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Expression < b.Expression
	})
	graph.Stats.Functions = len(graph.Functions)
	graph.Stats.ResolvedCalls = len(graph.Calls)
	graph.Stats.CandidateCalls = len(graph.Candidates)
	graph.Stats.UnresolvedCalls = len(graph.Unresolved)
	return graph
}

func importAliases(file *ast.File, packageNames map[string]string) map[string]string {
	aliases := map[string]string{}
	for _, imp := range file.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		alias := packageNames[path]
		if alias == "" {
			alias = filepath.Base(path)
		}
		if imp.Name != nil {
			alias = imp.Name.Name
		}
		if alias == "_" || alias == "." {
			continue
		}
		aliases[alias] = path
	}
	return aliases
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

type localBinding struct {
	name       string
	start, end token.Pos
}

func localBindings(receiver *ast.FieldList, params, results *ast.FieldList, body ast.Node) []localBinding {
	if body == nil {
		return nil
	}
	start, end := body.Pos(), body.End()
	var bindings []localBinding
	bindings = appendFieldBindings(bindings, receiver, start, end)
	bindings = appendFieldBindings(bindings, params, start, end)
	bindings = appendFieldBindings(bindings, results, start, end)

	parents := localNodeParents(body)
	ast.Inspect(body, func(node ast.Node) bool {
		if node == nil {
			return true
		}
		if _, ok := node.(*ast.FuncLit); ok {
			return false
		}
		switch x := node.(type) {
		case *ast.AssignStmt:
			if x.Tok != token.DEFINE {
				break
			}
			if parent, ok := parents[node].(*ast.TypeSwitchStmt); ok && parent.Assign == x {
				break
			}
			if parent, ok := parents[node].(*ast.CommClause); ok && parent.Comm == x {
				break
			}
			scopeStart, scopeEnd := localDeclarationScope(node, parents, end)
			for _, lhs := range x.Lhs {
				if name, ok := lhs.(*ast.Ident); ok {
					bindings = appendLocalBinding(bindings, name.Name, scopeStart, scopeEnd)
				}
			}
		case *ast.TypeSpec:
			bindings = appendLocalBinding(bindings, x.Name.Name, x.Name.Pos(), localScopeEnd(node, parents, end))
		case *ast.ValueSpec:
			scopeEnd := localScopeEnd(node, parents, end)
			for _, name := range x.Names {
				bindings = appendLocalBinding(bindings, name.Name, x.End(), scopeEnd)
			}
		case *ast.RangeStmt:
			if x.Tok == token.DEFINE {
				for _, expr := range []ast.Expr{x.Key, x.Value} {
					if name, ok := expr.(*ast.Ident); ok {
						bindings = appendLocalBinding(bindings, name.Name, x.Body.Pos(), x.Body.End())
					}
				}
			}
		case *ast.TypeSwitchStmt:
			if assign, ok := x.Assign.(*ast.AssignStmt); ok && assign.Tok == token.DEFINE {
				for _, lhs := range assign.Lhs {
					name, ok := lhs.(*ast.Ident)
					if !ok {
						continue
					}
					for _, rawClause := range x.Body.List {
						if clause, ok := rawClause.(*ast.CaseClause); ok {
							bindings = appendLocalBinding(bindings, name.Name, clause.Colon, clause.End())
						}
					}
				}
			}
		case *ast.CommClause:
			if assign, ok := x.Comm.(*ast.AssignStmt); ok && assign.Tok == token.DEFINE {
				for _, lhs := range assign.Lhs {
					if name, ok := lhs.(*ast.Ident); ok {
						bindings = appendLocalBinding(bindings, name.Name, x.Colon, x.End())
					}
				}
			}
		}
		return true
	})
	return bindings
}

func appendFieldBindings(bindings []localBinding, fields *ast.FieldList, start, end token.Pos) []localBinding {
	if fields == nil {
		return bindings
	}
	for _, field := range fields.List {
		for _, name := range field.Names {
			bindings = appendLocalBinding(bindings, name.Name, start, end)
		}
	}
	return bindings
}

func appendLocalBinding(bindings []localBinding, name string, start, end token.Pos) []localBinding {
	if name == "" || name == "_" || start == token.NoPos || end == token.NoPos || start >= end {
		return bindings
	}
	return append(bindings, localBinding{name: name, start: start, end: end})
}

func localNodeParents(root ast.Node) map[ast.Node]ast.Node {
	parents := make(map[ast.Node]ast.Node)
	var stack []ast.Node
	ast.Inspect(root, func(node ast.Node) bool {
		if node == nil {
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			return true
		}
		if _, ok := node.(*ast.FuncLit); ok {
			return false
		}
		if len(stack) > 0 {
			parents[node] = stack[len(stack)-1]
		}
		stack = append(stack, node)
		return true
	})
	return parents
}

func localScopeEnd(node ast.Node, parents map[ast.Node]ast.Node, fallback token.Pos) token.Pos {
	for parent := parents[node]; parent != nil; parent = parents[parent] {
		switch scope := parent.(type) {
		case *ast.BlockStmt:
			return scope.End()
		case *ast.CaseClause:
			return scope.End()
		case *ast.CommClause:
			return scope.End()
		}
	}
	return fallback
}

func localDeclarationScope(node ast.Node, parents map[ast.Node]ast.Node, fallback token.Pos) (token.Pos, token.Pos) {
	switch parent := parents[node].(type) {
	case *ast.IfStmt:
		if parent.Init == node {
			return node.End(), parent.End()
		}
	case *ast.ForStmt:
		if parent.Init == node || parent.Post == node {
			return node.End(), parent.End()
		}
	case *ast.SwitchStmt:
		if parent.Init == node {
			return node.End(), parent.End()
		}
	case *ast.TypeSwitchStmt:
		if parent.Init == node {
			return node.End(), parent.End()
		}
	}
	return node.End(), localScopeEnd(node, parents, fallback)
}

func visibleBindings(bindings []localBinding, position token.Pos) []localBinding {
	visible := make([]localBinding, 0, len(bindings))
	for _, binding := range bindings {
		if binding.start <= position && position < binding.end {
			visible = append(visible, binding)
		}
	}
	return visible
}

func shadowedAt(bindings []localBinding, name string, position token.Pos) bool {
	for _, binding := range bindings {
		if binding.name == name && binding.start <= position && position < binding.end {
			return true
		}
	}
	return false
}

func scanFunctionBody(
	graph *FunctionGraph,
	module, owner string,
	source sourceFile,
	body ast.Node,
	locals []localBinding,
	functionByName map[string]map[string]string,
	packageValues map[string]map[string]bool,
	methodByName map[string]map[string]bool,
) {
	ast.Inspect(body, func(node ast.Node) bool {
		if node == nil {
			return true
		}
		if _, ok := node.(*ast.FuncLit); ok {
			return false
		}
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}

		switch fun := unwrapCallExpr(call.Fun).(type) {
		case *ast.Ident:
			if shadowedAt(locals, fun.Name, call.Pos()) {
				addUnresolved(graph, owner, source, call, "identifier is shadowed by a local declaration", nil)
				return true
			}
			if target := functionByName[source.pkg][fun.Name]; target != "" {
				graph.Calls = append(graph.Calls, CallEdge{
					From: owner, To: target, File: source.rel,
					Line: source.fset.PositionFor(call.Pos(), false).Line,
					Kind: "direct", Confidence: "high",
				})
			} else if packageValues[source.pkg][fun.Name] {
				addUnresolved(graph, owner, source, call, "package-level value call", nil)
			} else {
				addUnresolved(graph, owner, source, call, "unclassified identifier (possibly builtin, conversion or indirect call)", nil)
			}

		case *ast.SelectorExpr:
			if receiver, ok := fun.X.(*ast.Ident); ok && !shadowedAt(locals, receiver.Name, call.Pos()) {
				if targetPackage, imported := source.aliases[receiver.Name]; imported {
					if targetPackage == module || strings.HasPrefix(targetPackage, module+"/") {
						if target := functionByName[targetPackage][fun.Sel.Name]; target != "" {
							graph.Calls = append(graph.Calls, CallEdge{
								From: owner, To: target, File: source.rel,
								Line: source.fset.PositionFor(call.Pos(), false).Line,
								Kind: "package-call", Confidence: "high",
							})
						} else {
							addUnresolved(graph, owner, source, call,
								"internal package selector was not matched to a function declaration", nil)
						}
					} else {
						graph.Stats.ExternalCalls++
					}
					return true
				}
			}

			candidates := relevantMethodCandidates(methodByName[fun.Sel.Name], source, module)
			if len(candidates) > 0 {
				for _, target := range candidates {
					graph.Candidates = append(graph.Candidates, CallEdge{
						From: owner, To: target, File: source.rel,
						Line: source.fset.PositionFor(call.Pos(), false).Line,
						Kind: "selector-name-match", Confidence: "low",
					})
				}
			}
			addUnresolved(graph, owner, source, call,
				"selector receiver type is not inferred; targets are method-name candidates",
				candidates)
		default:
			addUnresolved(graph, owner, source, call, "unclassified call-like expression", nil)
		}
		return true
	})
}

func relevantMethodCandidates(methods map[string]bool, source sourceFile, module string) []string {
	if len(methods) == 0 {
		return nil
	}
	allowed := map[string]bool{source.pkg: true}
	for _, imported := range source.aliases {
		if imported == module || strings.HasPrefix(imported, module+"/") {
			allowed[imported] = true
		}
	}
	var candidates []string
	for id := range methods {
		for pkg := range allowed {
			if strings.HasPrefix(id, pkg+".") {
				candidates = append(candidates, id)
				break
			}
		}
	}
	sort.Strings(candidates)
	return candidates
}

func unwrapCallExpr(expr ast.Expr) ast.Expr {
	for {
		switch x := expr.(type) {
		case *ast.ParenExpr:
			expr = x.X
		case *ast.IndexExpr:
			expr = x.X
		case *ast.IndexListExpr:
			expr = x.X
		default:
			return expr
		}
	}
}

func addUnresolved(graph *FunctionGraph, owner string, source sourceFile,
	call *ast.CallExpr, reason string, candidates []string) {
	graph.Unresolved = append(graph.Unresolved, UnresolvedCall{
		From:       owner,
		Expression: expressionName(call.Fun),
		File:       source.rel,
		Line:       source.fset.PositionFor(call.Pos(), false).Line,
		Reason:     reason,
		Candidates: append([]string(nil), candidates...),
	})
}

func expressionName(expr ast.Expr) string {
	switch x := expr.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.SelectorExpr:
		return expressionName(x.X) + "." + x.Sel.Name
	case *ast.IndexExpr:
		return expressionName(x.X)
	case *ast.IndexListExpr:
		return expressionName(x.X)
	case *ast.ParenExpr:
		return expressionName(x.X)
	case *ast.FuncLit:
		return "<func-literal>"
	default:
		return fmt.Sprintf("%T", expr)
	}
}

func collectFunctionLiterals(node ast.Node, visit func(*ast.FuncLit)) {
	ast.Inspect(node, func(current ast.Node) bool {
		if current == nil {
			return true
		}
		if literal, ok := current.(*ast.FuncLit); ok {
			visit(literal)
			return false
		}
		return true
	})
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
		return a.Kind < b.Kind
	})
}

func scanFunctionGraph(root, module string) (FunctionGraph, error) {
	sources, err := loadSourceFiles(root, module)
	if err != nil {
		return FunctionGraph{}, err
	}
	return buildFunctionGraph(module, sources), nil
}
