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
func (b *graphBuilder) addSSAFlowEvidence(sources []sourceFile, inventories ...MechanismReport) error {
	if len(b.sites) == 0 && (len(inventories) == 0 || len(inventories[0].Sites) == 0) {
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
	if len(inventories) != 0 {
		b.graph.Execution = executionAudit(b, sources, functions, targetID, inventories[0])
	}
	return nil
}

// Interprocedural evidence is context-insensitive: all observed direct
// callers contribute arguments and all observed returns contribute values.
// Unknown external callers, indirect callees, and heap aliases remain opaque.
type flowIndex struct {
	params   map[*ssa.Parameter][]ssa.Value
	captures map[*ssa.FreeVar][]ssa.Value
	returns  map[*ssa.Function][][]ssa.Value
	stores   map[ssa.Value][]ssa.Value
	memory   map[addressKey][]ssa.Value
}

func indexFlow(functions []*ssa.Function) flowIndex {
	index := flowIndex{
		params:   make(map[*ssa.Parameter][]ssa.Value),
		captures: make(map[*ssa.FreeVar][]ssa.Value),
		returns:  make(map[*ssa.Function][][]ssa.Value),
		stores:   make(map[ssa.Value][]ssa.Value),
		memory:   make(map[addressKey][]ssa.Value),
	}
	for _, fn := range functions {
		for _, block := range fn.Blocks {
			for _, instr := range block.Instrs {
				switch ins := instr.(type) {
				case *ssa.Return:
					index.returns[fn] = append(index.returns[fn], ins.Results)
				case *ssa.Store:
					index.stores[ins.Addr] = append(index.stores[ins.Addr], ins.Val)
				case *ssa.MakeClosure:
					if callee, ok := ins.Fn.(*ssa.Function); ok && len(callee.FreeVars) == len(ins.Bindings) {
						for i, binding := range ins.Bindings {
							free := callee.FreeVars[i]
							index.captures[free] = append(index.captures[free], binding)
						}
					}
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
	for _, fn := range functions {
		for _, block := range fn.Blocks {
			for _, instr := range block.Instrs {
				if store, ok := instr.(*ssa.Store); ok {
					for _, key := range index.addresses(store.Addr) {
						index.memory[key] = append(index.memory[key], store.Val)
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

// addressKey distinguishes fields and constant indices of the same allocation.
// Unknown indices or pointer arithmetic are not treated as equal addresses.
type addressKey struct {
	root ssa.Value
	path string
}

func concreteAddress(value ssa.Value) (addressKey, bool) {
	var path string
	for depth := 0; depth < 32; depth++ {
		switch v := value.(type) {
		case *ssa.Alloc, *ssa.Global:
			return addressKey{root: value, path: path}, true
		case *ssa.FieldAddr:
			path = fmt.Sprintf(".f%d%s", v.Field, path)
			value = v.X
		case *ssa.IndexAddr:
			index, ok := v.Index.(*ssa.Const)
			if !ok || index.Value == nil {
				return addressKey{}, false
			}
			path = "[" + index.Value.ExactString() + "]" + path
			value = v.X
		default:
			return addressKey{}, false
		}
	}
	return addressKey{}, false
}

// Direct pointer arguments and closure captures can carry address identities
// across functions. The bounded traversal collects only witnessed roots.
func (index flowIndex) addresses(root ssa.Value) []addressKey {
	pending := []ssa.Value{root}
	seen := map[ssa.Value]bool{}
	var keys []addressKey
	for len(pending) > 0 && len(seen) < 128 {
		v := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if v == nil || seen[v] {
			continue
		}
		seen[v] = true
		if key, ok := concreteAddress(v); ok {
			keys = append(keys, key)
			continue
		}
		switch x := v.(type) {
		case *ssa.Parameter:
			pending = append(pending, index.params[x]...)
		case *ssa.FreeVar:
			pending = append(pending, index.captures[x]...)
		case *ssa.Phi:
			pending = append(pending, x.Edges...)
		case *ssa.ChangeType:
			pending = append(pending, x.X)
		}
	}
	return keys
}

// Index writes once, rather than scanning all stores at every dereference.
// Ordering follows the sorted SSA function and instruction traversal.
func (index flowIndex) memoryValues(addr ssa.Value) []ssa.Value {
	values := append([]ssa.Value(nil), index.stores[addr]...)
	for _, key := range index.addresses(addr) {
		values = append(values, index.memory[key]...)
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
		case *ssa.FreeVar:
			pending = append(pending, index.captures[v]...)
		case *ssa.Call:
			pending = append(pending, index.resultValues(v, 0)...)
		case *ssa.Extract:
			if call, ok := v.Tuple.(*ssa.Call); ok {
				pending = append(pending, index.resultValues(call, v.Index)...)
			}
		case *ssa.UnOp:
			if v.Op == token.MUL {
				pending = append(pending, index.memoryValues(v.X)...)
			}
		default:
			leaves = append(leaves, value)
		}
	}
	return leaves, len(pending) > 0
}
