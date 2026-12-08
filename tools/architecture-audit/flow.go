package main

import (
	"fmt"
	"go/ast"
	"go/types"
	"sort"

	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/ssa"
	"golang.org/x/tools/go/ssa/ssautil"
)

// This pass records witnessed possible local targets. It does not assert a
// complete target set or promote dynamic sites to statically resolved calls.
func (b *graphBuilder) addSSAFlowEvidence(sources []sourceFile) error {
	if len(b.sites) == 0 {
		return nil
	}
	var initial []*packages.Package
	seenPackages := map[*packages.Package]bool{}
	for _, source := range sources {
		if p := source.loaded; p != nil && !seenPackages[p] {
			seenPackages[p] = true
			initial = append(initial, p)
		}
	}
	if len(initial) == 0 {
		return fmt.Errorf("audit: no typed packages for SSA flow analysis")
	}
	prog, pkgs := ssautil.Packages(initial, 0)
	for i, pkg := range pkgs {
		if pkg == nil {
			return fmt.Errorf("audit: cannot construct SSA for %s", initial[i].PkgPath)
		}
	}
	prog.Build()

	literals := map[*ast.FuncLit]string{}
	for _, body := range b.bodies {
		for literal, id := range body.ids {
			literals[literal] = id
		}
	}
	targetID := func(fn *ssa.Function) string {
		if literal, ok := fn.Syntax().(*ast.FuncLit); ok {
			return literals[literal]
		}
		if obj, ok := fn.Object().(*types.Func); ok && obj != nil {
			return b.functionID(obj)
		}
		return ""
	}
	visited := map[*ssa.Function]bool{}
	matched := map[int]bool{}
	var visit func(*ssa.Function)
	visit = func(fn *ssa.Function) {
		if fn == nil || visited[fn] {
			return
		}
		visited[fn] = true
		for _, child := range fn.AnonFuncs {
			visit(child)
		}
		for _, block := range fn.Blocks {
			for _, instr := range block.Instrs {
				call, ok := instr.(ssa.CallInstruction)
				if !ok {
					continue
				}
				common := call.Common()
				index, ok := b.sites[common.Pos()]
				if !ok {
					continue
				}
				matched[index] = true
				u := &b.graph.Unresolved[index]
				for _, value := range localFlowLeaves(common.Value) {
					id := ""
					if common.IsInvoke() {
						if boxed, ok := value.(*ssa.MakeInterface); ok {
							method := common.Method
							sel := types.NewMethodSet(boxed.X.Type()).Lookup(method.Pkg(), method.Name())
							if sel != nil {
								if obj, ok := sel.Obj().(*types.Func); ok && !b.isInterfaceMethod(obj) {
									id = b.functionID(obj)
								}
							}
						}
					} else {
						switch v := value.(type) {
						case *ssa.Function:
							id = targetID(v)
						case *ssa.MakeClosure:
							if fn, ok := v.Fn.(*ssa.Function); ok {
								id = targetID(fn)
							}
						}
					}
					if node, ok := b.nodes[id]; ok && node.Kind != "interface-method" {
						u.FlowTargets = append(u.FlowTargets, id)
					}
				}
			}
		}
	}
	for obj := range b.objects {
		visit(prog.FuncValue(obj))
	}
	for _, pkg := range pkgs {
		visit(pkg.Func("init"))
	}
	for index := range matched {
		u := &b.graph.Unresolved[index]
		sort.Strings(u.FlowTargets)
		n := 0
		for _, target := range u.FlowTargets {
			if n == 0 || u.FlowTargets[n-1] != target {
				u.FlowTargets[n] = target
				n++
			}
		}
		u.FlowTargets = u.FlowTargets[:n]
		u.SSAMatched = true
	}
	return nil
}

// Trace SSA copies and branch joins, with a per-site bound. Heap loads,
// parameters, call results and unsupported instructions are opaque leaves.
func localFlowLeaves(root ssa.Value) []ssa.Value {
	const maxValues = 256
	pending := []ssa.Value{root}
	seen := map[ssa.Value]bool{}
	var leaves []ssa.Value
	for len(pending) > 0 && len(seen) < maxValues {
		value := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if value == nil || seen[value] {
			continue
		}
		seen[value] = true
		switch v := value.(type) {
		case *ssa.Phi:
			pending = append(pending, v.Edges...)
		case *ssa.ChangeType:
			pending = append(pending, v.X)
		case *ssa.ChangeInterface:
			pending = append(pending, v.X)
		default:
			leaves = append(leaves, value)
		}
	}
	return leaves
}
