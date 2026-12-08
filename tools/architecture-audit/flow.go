package main

import (
	"fmt"
	"go/ast"
	"go/token"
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
	var functions []*ssa.Function
	matched := map[int]bool{}
	var visit func(*ssa.Function)
	visit = func(fn *ssa.Function) {
		if fn == nil || visited[fn] {
			return
		}
		visited[fn] = true
		functions = append(functions, fn)
		for _, child := range fn.AnonFuncs {
			visit(child)
		}
	}
	for obj := range b.objects {
		visit(prog.FuncValue(obj))
	}
	for _, pkg := range pkgs {
		visit(pkg.Func("init"))
	}
	// Stable order matters when the bounded traversal has to truncate.
	sort.Slice(functions, func(i, j int) bool {
		a, z := functions[i], functions[j]
		ap := prog.Fset.PositionFor(a.Pos(), false)
		zp := prog.Fset.PositionFor(z.Pos(), false)
		if ap.Filename != zp.Filename {
			return ap.Filename < zp.Filename
		}
		if ap.Offset != zp.Offset {
			return ap.Offset < zp.Offset
		}
		return a.String() < z.String()
	})
	flow := indexFlow(functions)
	for _, fn := range functions {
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
				leaves, truncated := flow.leaves(common.Value)
				u.SSATruncated = u.SSATruncated || truncated
				for _, value := range leaves {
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

// Interprocedural evidence is context-insensitive: all observed direct
// callers contribute arguments and all observed returns contribute values.
// Unknown external callers, indirect callees, and heap aliases remain opaque.
type flowIndex struct {
	params  map[*ssa.Parameter][]ssa.Value
	returns map[*ssa.Function][][]ssa.Value
}

func indexFlow(functions []*ssa.Function) flowIndex {
	index := flowIndex{
		params:  make(map[*ssa.Parameter][]ssa.Value),
		returns: make(map[*ssa.Function][][]ssa.Value),
	}
	for _, fn := range functions {
		for _, block := range fn.Blocks {
			for _, instr := range block.Instrs {
				switch ins := instr.(type) {
				case *ssa.Return:
					index.returns[fn] = append(index.returns[fn], ins.Results)
				case ssa.CallInstruction:
					call := ins.Common()
					callee := call.StaticCallee()
					if callee == nil || len(callee.Params) != len(call.Args) {
						continue
					}
					for i, arg := range call.Args {
						p := callee.Params[i]
						index.params[p] = append(index.params[p], arg)
					}
				}
			}
		}
	}
	return index
}

func (index flowIndex) resultValues(call *ssa.Call, result int) []ssa.Value {
	callee := call.Common().StaticCallee()
	if callee == nil {
		return nil
	}
	var values []ssa.Value
	for _, results := range index.returns[callee] {
		if result >= 0 && result < len(results) {
			values = append(values, results[result])
		}
	}
	return values
}

// A direct allocation can have multiple writes or escape. These writes
// provide possible values, never a complete points-to set or execution order.
func allocationStores(addr ssa.Value) []ssa.Value {
	alloc, ok := addr.(*ssa.Alloc)
	if !ok || alloc.Referrers() == nil {
		return nil
	}
	var values []ssa.Value
	for _, ref := range *alloc.Referrers() {
		if store, ok := ref.(*ssa.Store); ok && store.Addr == alloc {
			values = append(values, store.Val)
		}
	}
	return values
}

// Trace local SSA copies, direct argument/result flow and direct allocation
// stores. The bounded, cycle-safe traversal deliberately leaves unsupported
// aliasing, reflection and indirect call results opaque.
func (index flowIndex) leaves(root ssa.Value) ([]ssa.Value, bool) {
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
		case *ssa.Parameter:
			pending = append(pending, index.params[v]...)
		case *ssa.Call:
			pending = append(pending, index.resultValues(v, 0)...)
		case *ssa.Extract:
			if call, ok := v.Tuple.(*ssa.Call); ok {
				pending = append(pending, index.resultValues(call, v.Index)...)
			}
		case *ssa.UnOp:
			if v.Op == token.MUL {
				pending = append(pending, allocationStores(v.X)...)
			}
		default:
			leaves = append(leaves, value)
		}
	}
	return leaves, len(pending) > 0
}
