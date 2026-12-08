package main

import (
	"fmt"
	"go/token"
	"sort"
	"strings"

	"golang.org/x/tools/go/ssa"
)

type ExecutionHop struct {
	From, To string
	File     string
	Line     int
	Column   int
	Possible bool
}

type ExecutionEvent struct {
	Site MechanismSite
	Via  []ExecutionHop
}

type ExecutionTrace struct {
	Entry    string
	Events   []ExecutionEvent
	Possible bool
	Opaque   int
}

type ExecutionGroup struct {
	Operations []string
	Routes     []ExecutionTrace
}

type ExecutionRepeat struct {
	Operations []string
	First      int
	Second     int
	Trace      ExecutionTrace
}

type ExecutionReport struct {
	Entries           int
	ReturnedPaths     int
	IncompleteEntries int
	Groups            []ExecutionGroup
	Repeats           []ExecutionRepeat
}

type executionPosition struct {
	file         string
	line, column int
}

type executionIndex struct {
	nodes      map[string]FunctionNode
	functions  map[string]*ssa.Function
	sites      map[executionPosition]MechanismSite
	direct     map[executionPosition]CallEdge
	dynamic    map[executionPosition]UnresolvedCall
	files      map[string]string
	id         func(*ssa.Function) string
	fset       *token.FileSet
}

type executionFrame struct {
	fn    *ssa.Function
	block int
	next  int
	seen  []int
	via   []ExecutionHop
}

type executionState struct {
	frames []executionFrame
	trace  ExecutionTrace
}

const (
	executionMaxDepth  = 8
	executionMaxWork   = 2048
	executionMaxPaths  = 24
	executionMaxEvents = 32
	executionMaxQueue  = 64
)

func executionAudit(b *graphBuilder, sources []sourceFile, functions []*ssa.Function, id func(*ssa.Function) string, inventory MechanismReport) ExecutionReport {
	index := executionIndex{
		nodes: b.nodes, functions: map[string]*ssa.Function{},
		sites: map[executionPosition]MechanismSite{}, direct: map[executionPosition]CallEdge{},
		dynamic: map[executionPosition]UnresolvedCall{}, files: map[string]string{}, id: id,
	}
	for _, source := range sources {
		index.fset = source.fset
		index.files[source.fset.PositionFor(source.file.Pos(), false).Filename] = source.rel
	}
	for _, fn := range functions {
		if name := id(fn); name != "" && len(fn.Blocks) > 0 {
			if _, ok := b.nodes[name]; ok && index.functions[name] == nil {
				index.functions[name] = fn
			}
		}
	}
	for _, site := range inventory.Sites {
		// Predicates and channel syntax are separate source observations,
		// not synchronous operation calls.
		if site.Category == "state-predicate" || !strings.Contains(site.Operation, ".") {
			continue
		}
		index.sites[executionPosition{site.File, site.Line, site.Column}] = site
	}
	for _, edge := range b.graph.Calls {
		index.direct[executionPosition{edge.File, edge.Line, edge.Column}] = edge
	}
	for _, site := range b.graph.Unresolved {
		index.dynamic[executionPosition{site.File, site.Line, site.Column}] = site
	}
	var entries []string
	for name := range index.functions {
		node := index.nodes[name]
		if node.Kind == "function" || node.Kind == "method" {
			entries = append(entries, name)
		}
	}
	sort.Strings(entries)
	var report ExecutionReport
	buckets := map[string]map[string]ExecutionTrace{}
	repeats := map[string]bool{}
	for _, entry := range entries {
		report.Entries++
		traces, returned, incomplete := index.explore(entry)
		report.ReturnedPaths += returned
		if incomplete {
			report.IncompleteEntries++
		}
		for _, trace := range traces {
			ops, physical := executionKeys(trace.Events)
			// Require a genuinely interprocedural route and two distinct
			// operation kinds, including a non-concurrency mechanism.
			if !interestingExecution(trace, ops) {
				continue
			}
			key := strings.Join(ops, "\x00")
			if buckets[key] == nil {
				buckets[key] = map[string]ExecutionTrace{}
			}
			prior, exists := buckets[key][physical]
			if !exists || (prior.Possible && !trace.Possible) ||
				(prior.Possible == trace.Possible && prior.Opaque > trace.Opaque) {
				buckets[key][physical] = trace
			}
			for _, repeat := range repeatedExecution(trace, ops) {
				key := physical + fmt.Sprintf("|%d|%d|%d", repeat.First, repeat.Second, len(repeat.Operations))
				if !repeats[key] {
					repeats[key] = true
					report.Repeats = append(report.Repeats, repeat)
				}
			}
		}
	}
	var keys []string
	for key, routes := range buckets {
		if len(routes) > 1 {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	for _, key := range keys {
		group := ExecutionGroup{Operations: strings.Split(key, "\x00")}
		var physical []string
		for route := range buckets[key] {
			physical = append(physical, route)
		}
		sort.Strings(physical)
		for _, route := range physical {
			group.Routes = append(group.Routes, buckets[key][route])
		}
		report.Groups = append(report.Groups, group)
	}
	return report
}

func (index executionIndex) position(pos token.Pos) executionPosition {
	p := index.fset.PositionFor(pos, false)
	return executionPosition{index.files[p.Filename], p.Line, p.Column}
}

func cloneExecution(state executionState) executionState {
	state.frames = append([]executionFrame(nil), state.frames...)
	state.trace.Events = append([]ExecutionEvent(nil), state.trace.Events...)
	return state
}

// Follow SSA control-flow successors, not a source-order union of branches.
// Only returned root paths are compared. Loop backedges, recursion, and
// exhausted budgets mark the entry incomplete; asynchronous calls and
// unmodeled effects remain explicit opaque boundaries.
func (index executionIndex) explore(entry string) ([]ExecutionTrace, int, bool) {
	initial := executionState{
		frames: []executionFrame{{fn: index.functions[entry], seen: []int{0}}},
		trace:  ExecutionTrace{Entry: entry},
	}
	pending := []executionState{initial}
	var traces []ExecutionTrace
	returned, work := 0, 0
	incomplete := false
	push := func(state executionState) {
		if len(pending) >= executionMaxQueue {
			incomplete = true
			return
		}
		pending = append(pending, state)
	}
	for len(pending) > 0 && work < executionMaxWork && returned < executionMaxPaths {
		state := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		for len(state.frames) > 0 && work < executionMaxWork {
			work++
			frame := &state.frames[len(state.frames)-1]
			block := frame.fn.Blocks[frame.block]
			if frame.next >= len(block.Instrs) {
				for i := len(block.Succs) - 1; i >= 0; i-- {
					target := block.Succs[i].Index
					if containsBlock(frame.seen, target) {
						incomplete = true
						continue
					}
					branch := cloneExecution(state)
					child := &branch.frames[len(branch.frames)-1]
					child.block, child.next = target, 0
					child.seen = append(append([]int(nil), child.seen...), target)
					push(branch)
				}
				break
			}
			instr := block.Instrs[frame.next]
			frame.next++
			switch call := instr.(type) {
			case *ssa.Return:
				state.frames = state.frames[:len(state.frames)-1]
				if len(state.frames) == 0 {
					returned++
					if len(state.trace.Events) >= 2 {
						traces = append(traces, state.trace)
					}
				}
			case *ssa.Go, *ssa.Defer:
				state.trace.Opaque++
			case *ssa.Call:
				pos := index.position(call.Common().Pos())
				owner := index.id(frame.fn)
				if site, ok := index.sites[pos]; ok && site.Owner == owner {
					if len(state.trace.Events) >= executionMaxEvents {
						incomplete = true
						state.frames = nil
						continue
					}
					state.trace.Events = append(state.trace.Events, ExecutionEvent{
						Site: site, Via: append([]ExecutionHop(nil), frame.via...),
					})
					if call.Common().IsInvoke() {
						state.trace.Possible = true
					}
					continue
				}
				if edge, ok := index.direct[pos]; ok && edge.From == owner {
					if index.enter(&state, frame, edge.To, pos, false) {
						continue
					}
					incomplete = true
					state.trace.Opaque++
					continue
				}
				if site, ok := index.dynamic[pos]; ok && site.From == owner && len(site.FlowTargets) > 0 {
					for i := len(site.FlowTargets) - 1; i >= 0; i-- {
						branch := cloneExecution(state)
						parent := &branch.frames[len(branch.frames)-1]
						if index.enter(&branch, parent, site.FlowTargets[i], pos, true) {
							branch.trace.Possible = true
							push(branch)
						} else {
							incomplete = true
						}
					}
					// Possible targets are not exhaustive. Keep the unknown
					// alternative and do not treat it as an empty proof.
					state.trace.Possible = true
					state.trace.Opaque++
					continue
				}
				if _, ok := call.Common().Value.(*ssa.Builtin); !ok {
					state.trace.Opaque++
				}
			}
		}
	}
	return traces, returned, incomplete || len(pending) > 0 || work >= executionMaxWork
}

func containsBlock(blocks []int, target int) bool {
	for _, block := range blocks {
		if block == target {
			return true
		}
	}
	return false
}

func (index executionIndex) enter(state *executionState, parent *executionFrame, target string, pos executionPosition, possible bool) bool {
	fn := index.functions[target]
	if fn == nil || len(state.frames) >= executionMaxDepth {
		return false
	}
	for _, frame := range state.frames {
		if frame.fn == fn {
			return false
		}
	}
	via := append(append([]ExecutionHop(nil), parent.via...), ExecutionHop{
		From: index.id(parent.fn), To: target, File: pos.file, Line: pos.line, Column: pos.column, Possible: possible,
	})
	state.frames = append(state.frames, executionFrame{fn: fn, seen: []int{0}, via: via})
	return true
}

func executionKeys(events []ExecutionEvent) ([]string, string) {
	var operations []string
	var physical strings.Builder
	for _, event := range events {
		site := event.Site
		operations = append(operations, site.Category+"|"+site.Operation)
		fmt.Fprintf(&physical, "%q:%d:%d;", site.File, site.Line, site.Column)
	}
	return operations, physical.String()
}

func interestingExecution(trace ExecutionTrace, ops []string) bool {
	unique := map[string]bool{}
	nested, nonConcurrency := false, false
	for i, event := range trace.Events {
		unique[ops[i]] = true
		nested = nested || len(event.Via) > 0
		nonConcurrency = nonConcurrency || event.Site.Category != "concurrency"
	}
	return nested && nonConcurrency && len(unique) >= 2
}

// Compare contiguous repeated sequences inside one returned path. Different
// argument values, predicates, transactions and retry semantics still need
// manual verification; a repeat is never an automatic deletion instruction.
func repeatedExecution(trace ExecutionTrace, ops []string) []ExecutionRepeat {
	var result []ExecutionRepeat
	for start := 0; start < len(ops); start++ {
		for size := (len(ops) - start) / 2; size >= 2; size-- {
			second := start + size
			first, next := ops[start:second], ops[second:second+size]
			if first[0] == first[1] && size == 2 {
				continue
			}
			if strings.Join(first, "\x00") == strings.Join(next, "\x00") {
				result = append(result, ExecutionRepeat{Operations: append([]string(nil), first...), First: start, Second: second, Trace: trace})
				break
			}
		}
	}
	return result
}
