package main

import (
	"fmt"
	"go/ast"
	"go/types"
	"sort"
	"strings"
)

// Review findings are evidence for a human decision, not hard violations.
// They are deliberately separate from the untyped baseline regression gate.
type ReviewLocation struct {
	Symbol string
	File   string
	Line   int
}

type ReviewFinding struct {
	Rule     string
	Symbol   string
	File     string
	Line     int
	Evidence string
	Related  []ReviewLocation
}

func reviewArchitecture(module string, sources []sourceFile, graph FunctionGraph, edges []Edge) []ReviewFinding {
	nodes := make(map[string]FunctionNode, len(graph.Functions))
	for _, node := range graph.Functions {
		nodes[node.ID] = node
	}
	var findings []ReviewFinding
	add := func(rule, id, evidence string, related []ReviewLocation) {
		node, ok := nodes[id]
		if !ok {
			return
		}
		loc := node.Locations[0]
		findings = append(findings, ReviewFinding{
			Rule: rule, Symbol: id, File: loc.File, Line: loc.Line,
			Evidence: evidence, Related: related,
		})
	}
	refs := map[string]map[string]bool{}
	roots := map[string]bool{}
	cross := map[string]int{}
	counts := map[string]int{}
	typed := graphBuilder{nodes: nodes}
	for _, source := range sources {
		if source.info == nil {
			continue
		}
		for _, raw := range source.file.Decls {
			owner := ""
			if decl, ok := raw.(*ast.FuncDecl); ok {
				id, _, _ := functionIdentity(source, decl)
				if _, exists := nodes[id]; exists && !source.generated {
					owner = id
					if decl.Recv != nil || decl.Name.IsExported() || decl.Name.Name == "init" ||
						decl.Name.Name == "main" || decl.Name.Name == "_" || decl.Body == nil ||
						hasCompilerDirective(decl) {
						roots[id] = true
					}
					if target := exactForwardTarget(source, decl, &typed); target != "" && target != id {
						if targetNode, ok := nodes[target]; ok {
							loc := targetNode.Locations[0]
							add("exact-forwarder-candidate", id, "Same function signature and unchanged positional parameters forwarded to one internal function; semantic facade may be intentional", []ReviewLocation{{Symbol: target, File: loc.File, Line: loc.Line}})
						}
					}
				}
			}
			ast.Inspect(raw, func(n ast.Node) bool {
				ident, ok := n.(*ast.Ident)
				if !ok {
					return true
				}
				fn, ok := source.info.Uses[ident].(*types.Func)
				if !ok {
					return true
				}
				id := typed.functionID(fn)
				target, exists := nodes[id]
				if !exists {
					return true
				}
				counts[id]++
				if source.pkg != target.Package {
					cross[id]++
				}
				if owner == "" {
					// Package initializers and generated bodies are roots.
					roots[id] = true
				} else {
					if refs[owner] == nil {
						refs[owner] = map[string]bool{}
					}
					refs[owner][id] = true
				}
				return true
			})
		}
	}
	// All known SSA targets are kept alive conservatively, even when the
	// source call is not known to execute.
	for _, site := range graph.Unresolved {
		for _, target := range site.FlowTargets {
			roots[target] = true
		}
	}
	reached := map[string]bool{}
	var pending []string
	for id := range roots {
		pending = append(pending, id)
	}
	for len(pending) > 0 {
		id := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if reached[id] {
			continue
		}
		reached[id] = true
		for target := range refs[id] {
			pending = append(pending, target)
		}
	}
	for _, node := range graph.Functions {
		if node.Kind != "function" {
			continue
		}
		// Methods may implement interfaces implicitly; they are not
		// candidates based on absent textual references.
		if node.Exported && cross[node.ID] == 0 {
			add("api-no-cross-package-reference", node.ID,
				fmt.Sprintf("No typed cross-package reference in active non-test sources; %d total observed references. External consumers and tests are not covered", counts[node.ID]), nil)
		} else if !node.Exported && !reached[node.ID] {
			add("private-function-unreached-candidate", node.ID,
				fmt.Sprintf("Not reached from conservative source-reference roots; %d typed references. Tests, inactive files, external/unsafe mechanisms and untyped sources are not covered", counts[node.ID]), nil)
		}
	}
	findings = append(findings, duplicateInterfaces(sources)...)
	for _, edge := range edges {
		runtime := edge.From == module || withinModule(edge.From, module+"/src") ||
			withinModule(edge.From, module+"/internal") || withinModule(edge.From, module+"/plugins")
		support := withinModule(edge.To, module+"/examples") ||
			withinModule(edge.To, module+"/tools") || withinModule(edge.To, module+"/tests")
		if runtime && support {
			findings = append(findings, ReviewFinding{
				Rule: "runtime-support-dependency", Symbol: edge.From + " -> " + edge.To,
				File: edge.File, Line: edge.Line,
				Evidence: "Runtime package imports example, tool or test-support layer; review dependency direction",
			})
		}
	}
	sort.Slice(findings, func(i, j int) bool {
		a, b := findings[i], findings[j]
		if a.Rule != b.Rule {
			return a.Rule < b.Rule
		}
		if a.Symbol != b.Symbol {
			return a.Symbol < b.Symbol
		}
		if a.File != b.File {
			return a.File < b.File
		}
		return a.Line < b.Line
	})
	return findings
}

func hasCompilerDirective(decl *ast.FuncDecl) bool {
	if decl.Doc == nil {
		return false
	}
	for _, comment := range decl.Doc.List {
		if strings.HasPrefix(comment.Text, "//go:") || strings.HasPrefix(comment.Text, "//export ") {
			return true
		}
	}
	return false
}

// Require the same signature, exactly one call, and the original parameters
// in order. Exclude receivers, generics, variadics, conversions and side effects.
func exactForwardTarget(source sourceFile, decl *ast.FuncDecl, typed *graphBuilder) string {
	if decl.Recv != nil || decl.Body == nil || len(decl.Body.List) != 1 {
		return ""
	}
	fn, ok := source.info.Defs[decl.Name].(*types.Func)
	if !ok {
		return ""
	}
	sig, ok := fn.Type().(*types.Signature)
	if !ok || sig.Variadic() || sig.TypeParams().Len() != 0 {
		return ""
	}
	var expr ast.Expr
	switch stmt := decl.Body.List[0].(type) {
	case *ast.ReturnStmt:
		if len(stmt.Results) != 1 {
			return ""
		}
		expr = stmt.Results[0]
	case *ast.ExprStmt:
		if sig.Results().Len() != 0 {
			return ""
		}
		expr = stmt.X
	default:
		return ""
	}
	call, ok := ast.Unparen(expr).(*ast.CallExpr)
	if !ok || len(call.Args) != sig.Params().Len() || call.Ellipsis.IsValid() {
		return ""
	}
	var obj types.Object
	switch callee := ast.Unparen(call.Fun).(type) {
	case *ast.Ident:
		obj = source.info.Uses[callee]
	case *ast.SelectorExpr:
		if source.info.Selections[callee] != nil {
			return ""
		}
		obj = source.info.Uses[callee.Sel]
	}
	target, ok := obj.(*types.Func)
	if !ok || !types.Identical(sig, target.Type()) {
		return ""
	}
	for i, arg := range call.Args {
		ident, ok := ast.Unparen(arg).(*ast.Ident)
		if !ok || source.info.Uses[ident] != sig.Params().At(i) {
			return ""
		}
	}
	return typed.functionID(target)
}

type interfaceReview struct {
	location ReviewLocation
	typ      *types.Interface
}

// Compare nonempty ordinary method-set interfaces by compiler type identity,
// not textual signatures. Type aliases and generic constraints are excluded.
func duplicateInterfaces(sources []sourceFile) []ReviewFinding {
	buckets := map[string][]interfaceReview{}
	for _, source := range sources {
		if source.generated || source.info == nil {
			continue
		}
		for _, raw := range source.file.Decls {
			decl, ok := raw.(*ast.GenDecl)
			if !ok {
				continue
			}
			for _, rawSpec := range decl.Specs {
				spec, ok := rawSpec.(*ast.TypeSpec)
				if !ok || spec.Assign.IsValid() || spec.TypeParams != nil {
					continue
				}
				obj, ok := source.info.Defs[spec.Name].(*types.TypeName)
				if !ok {
					continue
				}
				iface, ok := obj.Type().Underlying().(*types.Interface)
				if !ok || !iface.IsMethodSet() || iface.NumMethods() == 0 {
					continue
				}
				var names []string
				for i := 0; i < iface.NumMethods(); i++ {
					method := iface.Method(i)
					names = append(names, method.Id())
				}
				sort.Strings(names)
				key := strings.Join(names, "|")
				loc := ReviewLocation{Symbol: source.pkg + "." + spec.Name.Name,
					File: source.rel, Line: source.fset.PositionFor(spec.Pos(), false).Line}
				buckets[key] = append(buckets[key], interfaceReview{location: loc, typ: iface})
			}
		}
	}
	var findings []ReviewFinding
	for _, bucket := range buckets {
		sort.Slice(bucket, func(i, j int) bool {
			return bucket[i].location.Symbol < bucket[j].location.Symbol
		})
		used := make([]bool, len(bucket))
		for i, candidate := range bucket {
			if used[i] {
				continue
			}
			var peers []ReviewLocation
			for j := i + 1; j < len(bucket); j++ {
				if !used[j] && types.Identical(candidate.typ, bucket[j].typ) {
					used[j] = true
					peers = append(peers, bucket[j].location)
				}
			}
			if len(peers) == 0 {
				continue
			}
			loc := candidate.location
			findings = append(findings, ReviewFinding{
				Rule: "identical-interface-method-set", Symbol: loc.Symbol, File: loc.File, Line: loc.Line,
				Evidence: "Compiler-identical nonempty interface method sets; separate semantic contracts may be intentional",
				Related:  peers,
			})
		}
	}
	return findings
}
