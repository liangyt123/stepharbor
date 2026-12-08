package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"go/ast"
	"go/format"
	"go/token"
	"go/types"
	"sort"
	"strings"
)

type StructureGroup struct {
	Fingerprint string
	Members     []ReviewLocation
}

type ForwardChain struct {
	Members []ReviewLocation
	Cycle   bool
}

type ComponentOverlap struct {
	Left, Right string
	Shared      []string
	LeftOnly    []string
	RightOnly   []string
}

type StructureReport struct {
	IdenticalBodies []StructureGroup
	ForwardChains   []ForwardChain
	Overlap         []ComponentOverlap
}

// Exact formatted syntax plus typed external/member references and signature.
// Retain literals, identifiers, and operators; do not equate renamed locals
// or differently typed calls. The result is structural, not semantic equality.
func structuralAudit(sources []sourceFile, review []ReviewFinding, mechanisms MechanismReport) StructureReport {
	var report StructureReport
	buckets := map[string][]ReviewLocation{}
	qualifier := func(p *types.Package) string { return p.Path() }
	for _, source := range sources {
		if source.info == nil || source.generated {
			continue
		}
		for _, raw := range source.file.Decls {
			decl, ok := raw.(*ast.FuncDecl)
			if !ok || decl.Body == nil || len(decl.Body.List) < 3 {
				continue
			}
			fn, ok := source.info.Defs[decl.Name].(*types.Func)
			if !ok {
				continue
			}
			sig, ok := fn.Type().(*types.Signature)
			if !ok || sig.TypeParams().Len() != 0 || sig.RecvTypeParams().Len() != 0 {
				continue
			}
			var body bytes.Buffer
			if err := format.Node(&body, token.NewFileSet(), decl.Body); err != nil {
				continue
			}
			var evidence strings.Builder
			evidence.WriteString(types.TypeString(sig, qualifier))
			if sig.Recv() != nil {
				evidence.WriteString(types.TypeString(sig.Recv().Type(), qualifier))
			}
			ast.Inspect(decl.Body, func(n ast.Node) bool {
				ident, ok := n.(*ast.Ident)
				if !ok {
					return true
				}
				obj := source.info.Uses[ident]
				if obj != nil {
					fmt.Fprintf(&evidence, "|%T:%s", obj, types.ObjectString(obj, qualifier))
				}
				return true
			})
			hash := sha256.Sum256([]byte(body.String() + "\n" + evidence.String()))
			key := fmt.Sprintf("%x", hash)
			id, _, _ := functionIdentity(source, decl)
			buckets[key] = append(buckets[key], ReviewLocation{
				Symbol: id, File: source.rel, Line: source.fset.PositionFor(decl.Pos(), false).Line,
			})
		}
	}
	for key, members := range buckets {
		if len(members) < 2 {
			continue
		}
		sort.Slice(members, func(i, j int) bool { return members[i].Symbol < members[j].Symbol })
		report.IdenticalBodies = append(report.IdenticalBodies, StructureGroup{Fingerprint: key, Members: members})
	}
	sort.Slice(report.IdenticalBodies, func(i, j int) bool {
		return report.IdenticalBodies[i].Fingerprint < report.IdenticalBodies[j].Fingerprint
	})
	report.ForwardChains = forwardingChains(review)
	report.Overlap = mechanismOverlap(mechanisms)
	return report
}

func forwardingChains(review []ReviewFinding) []ForwardChain {
	next := map[string]ReviewLocation{}
	locations := map[string]ReviewLocation{}
	var starts []string
	for _, finding := range review {
		if finding.Rule != "exact-forwarder-candidate" || len(finding.Related) != 1 {
			continue
		}
		next[finding.Symbol] = finding.Related[0]
		locations[finding.Symbol] = ReviewLocation{Symbol: finding.Symbol, File: finding.File, Line: finding.Line}
		starts = append(starts, finding.Symbol)
	}
	sort.Strings(starts)
	var chains []ForwardChain
	for _, start := range starts {
		chain := ForwardChain{Members: []ReviewLocation{locations[start]}}
		seen := map[string]bool{start: true}
		id := start
		for len(chain.Members) < 64 {
			target, ok := next[id]
			if !ok {
				break
			}
			chain.Members = append(chain.Members, target)
			if seen[target.Symbol] {
				chain.Cycle = true
				break
			}
			seen[target.Symbol] = true
			id = target.Symbol
		}
		if len(chain.Members) >= 3 {
			chains = append(chains, chain)
		}
	}
	return chains
}

// Compare exact operation inventories of packages, not name similarity.
// Shared generic primitives alone are not enough: require at least two
// distinct common operations, including a non-concurrency mechanism.
func mechanismOverlap(report MechanismReport) []ComponentOverlap {
	operations := map[string]map[string]bool{}
	for _, site := range report.Sites {
		if operations[site.Package] == nil {
			operations[site.Package] = map[string]bool{}
		}
		operations[site.Package][site.Category+"|"+site.Operation] = true
	}
	var packages []string
	for pkg := range operations {
		packages = append(packages, pkg)
	}
	sort.Strings(packages)
	var result []ComponentOverlap
	for i, left := range packages {
		for _, right := range packages[i+1:] {
			item := ComponentOverlap{Left: left, Right: right}
			nonConcurrency := false
			for op := range operations[left] {
				if operations[right][op] {
					item.Shared = append(item.Shared, op)
					nonConcurrency = nonConcurrency || !strings.HasPrefix(op, "concurrency|")
				} else {
					item.LeftOnly = append(item.LeftOnly, op)
				}
			}
			if len(item.Shared) < 2 || !nonConcurrency {
				continue
			}
			for op := range operations[right] {
				if !operations[left][op] {
					item.RightOnly = append(item.RightOnly, op)
				}
			}
			sort.Strings(item.Shared)
			sort.Strings(item.LeftOnly)
			sort.Strings(item.RightOnly)
			result = append(result, item)
		}
	}
	return result
}
