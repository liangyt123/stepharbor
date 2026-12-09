package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"go/ast"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type Finding struct {
	Rule     string
	Symbol   string
	File     string
	Line     int
	Value    int
	Limit    int
	Evidence string
	Hard     bool
}

type Edge struct {
	From string
	To   string
	File string
	Line int
}

type Package struct {
	Name      string
	Functions int
	Exports   int
	FanIn     int
	FanOut    int
	Depth     int
	Component int
	Cyclic    bool
}

type Report struct {
	Module        string
	Structure     StructureReport
	Mechanisms    MechanismReport
	Semantics     []SemanticSite
	Review        []ReviewFinding
	Build         BuildConfig
	Packages      []Package
	Edges         []Edge
	Components    []Component
	Cycles        []Cycle
	FunctionGraph FunctionGraph
	Findings      []Finding
	Regressions   []Finding
}

type Limits struct {
	Complexity int
	Lines      int
	Nesting    int
}

func measure(body *ast.BlockStmt) (complexity, nesting int) {
	complexity = 1
	if body == nil {
		return complexity, 0
	}

	depth := 0
	var stack []bool
	ast.Inspect(body, func(n ast.Node) bool {
		if n == nil {
			if len(stack) == 0 {
				return true
			}
			last := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if last {
				depth--
			}
			return true
		}

		// Function literals are measured as independent graph nodes. Do not
		// charge their branches or nesting to the enclosing function.
		if _, ok := n.(*ast.FuncLit); ok {
			return false
		}

		control := false
		switch x := n.(type) {
		case *ast.IfStmt, *ast.ForStmt, *ast.RangeStmt:
			complexity++
			control = true
		case *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt:
			control = true
		case *ast.CaseClause:
			if x.List != nil {
				complexity++
			}
		case *ast.CommClause:
			if x.Comm != nil {
				complexity++
			}
		case *ast.BinaryExpr:
			if x.Op == token.LAND || x.Op == token.LOR {
				complexity++
			}
		}

		if control {
			depth++
			if depth > nesting {
				nesting = depth
			}
		}
		stack = append(stack, control)
		return true
	})
	return complexity, nesting
}

func moduleName(root string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == "module" {
			return strings.Trim(fields[1], "\""), nil
		}
	}
	return "", fmt.Errorf("missing module directive")
}

func scan(root string, limits Limits, boundary, includeFunctionGraph bool) (Report, error) {
	var report Report
	module, err := moduleName(root)
	if err != nil {
		return report, err
	}
	sources, build, err := loadSourceFiles(root, module, includeFunctionGraph)
	if err != nil {
		return report, err
	}

	report.Build = build
	report.Module = module
	packages := map[string]*Package{}
	imports := map[string]map[string]bool{}

	for _, source := range sources {
		f := source.file
		pkg := source.pkg
		p := packages[pkg]
		if p == nil {
			p = &Package{Name: pkg}
			packages[pkg] = p
			imports[pkg] = map[string]bool{}
		}

		for _, imp := range f.Imports {
			target, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				return report, err
			}
			if target != module && !strings.HasPrefix(target, module+"/") {
				continue
			}

			imports[pkg][target] = true
			line := source.fset.PositionFor(imp.Pos(), false).Line
			report.Edges = append(report.Edges, Edge{
				From: pkg,
				To:   target,
				File: source.rel,
				Line: line,
			})

			core := pkg == module ||
				withinModule(pkg, module+"/src") ||
				withinModule(pkg, module+"/internal")
			if boundary && core && withinModule(target, module+"/plugins") {
				report.Findings = append(report.Findings, Finding{
					Rule:     "core-plugin",
					Symbol:   pkg + " -> " + target,
					File:     source.rel,
					Line:     line,
					Value:    1,
					Evidence: "Core directly imports a concrete plugin",
					Hard:     true,
				})
			}
		}

		if source.generated {
			continue
		}
		initOrdinal := 0
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					switch s := spec.(type) {
					case *ast.TypeSpec:
						if s.Name.IsExported() {
							p.Exports++
						}
					case *ast.ValueSpec:
						if len(s.Values) != 0 {
							initOrdinal++
							owner := fmt.Sprintf("%s.<initializer@%s#%d>", pkg, source.rel, initOrdinal)
							for literal, id := range closureIDs(owner, source.rel, s) {
								addMetricFindings(&report, source, id, literal, literal.Body, limits)
							}
						}
						for _, name := range s.Names {
							if name.IsExported() {
								p.Exports++
							}
						}
					}
				}
			case *ast.FuncDecl:
				p.Functions++
				if d.Name.IsExported() {
					p.Exports++
				}
				if d.Body == nil {
					continue
				}

				symbol, _, _ := functionIdentity(source, d)
				line := source.fset.PositionFor(d.Pos(), false).Line
				addMetricFindings(&report, source, symbol, d, d.Body, limits)
				for literal, id := range closureIDs(symbol, source.rel, d.Body) {
					addMetricFindings(&report, source, id, literal, literal.Body, limits)
				}

				if len(d.Body.List) == 1 {
					if ret, ok := d.Body.List[0].(*ast.ReturnStmt); ok && len(ret.Results) == 1 {
						if _, ok := ret.Results[0].(*ast.CallExpr); ok && d.Name.IsExported() {
							report.Findings = append(report.Findings, Finding{
								Rule:     "forwarder",
								Symbol:   symbol,
								File:     source.rel,
								Line:     line,
								Value:    1,
								Evidence: "Single return of a call-like expression (including conversions); review before changing",
							})
						}
					}
				}
			}
		}
	}

	sort.Slice(report.Edges, func(i, j int) bool {
		a, b := report.Edges[i], report.Edges[j]
		if a.From != b.From {
			return a.From < b.From
		}
		if a.To != b.To {
			return a.To < b.To
		}
		if a.File != b.File {
			return a.File < b.File
		}
		return a.Line < b.Line
	})

	report.Components, report.Cycles = graphMetrics(packages, imports, report.Edges)
	for _, cycle := range report.Cycles {
		file, line := "", 0
		if len(cycle.Edges) > 0 {
			file, line = cycle.Edges[0].File, cycle.Edges[0].Line
		}
		report.Findings = append(report.Findings, Finding{
			Rule:     "package-cycle",
			Symbol:   strings.Join(cycle.Path, " -> "),
			File:     file,
			Line:     line,
			Value:    len(cycle.Packages),
			Limit:    0,
			Evidence: "Packages belong to one strongly connected component in the selected build's source import graph",
		})
	}

	for _, p := range packages {
		report.Packages = append(report.Packages, *p)
	}
	sort.Slice(report.Packages, func(i, j int) bool {
		return report.Packages[i].Name < report.Packages[j].Name
	})

	if includeFunctionGraph {
		report.Mechanisms = mechanismAudit(module, sources)
		report.Semantics = semanticAudit(sources)
		report.FunctionGraph, err = buildFunctionGraph(module, sources, report.Mechanisms)
		if err != nil {
			return report, err
		}
		report.Review = reviewArchitecture(module, sources, report.FunctionGraph, report.Edges)
		report.Structure = structuralAudit(sources, report.Review, report.Mechanisms)
	}

	sort.Slice(report.Findings, func(i, j int) bool {
		a, b := report.Findings[i], report.Findings[j]
		if a.Rule != b.Rule {
			return a.Rule < b.Rule
		}
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Symbol < b.Symbol
	})
	return report, nil
}

func addMetricFindings(report *Report, source sourceFile, symbol string, node ast.Node, body *ast.BlockStmt, limits Limits) {
	line := source.fset.PositionFor(node.Pos(), false).Line
	complexity, nesting := measure(body)
	lines := source.fset.PositionFor(node.End(), false).Line - line + 1
	metrics := []struct {
		name  string
		value int
		limit int
	}{
		{name: "complexity", value: complexity, limit: limits.Complexity},
		{name: "function-lines", value: lines, limit: limits.Lines},
		{name: "nesting", value: nesting, limit: limits.Nesting},
	}
	for _, metric := range metrics {
		if metric.value > metric.limit {
			report.Findings = append(report.Findings, Finding{
				Rule:     metric.name,
				Symbol:   symbol,
				File:     source.rel,
				Line:     line,
				Value:    metric.value,
				Limit:    metric.limit,
				Evidence: "AST threshold exceeded; review before splitting",
			})
		}
	}
}

func receiverName(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.StarExpr:
		return receiverName(x.X)
	case *ast.IndexExpr:
		return receiverName(x.X)
	case *ast.IndexListExpr:
		return receiverName(x.X)
	case *ast.ParenExpr:
		return receiverName(x.X)
	case *ast.SelectorExpr:
		return x.Sel.Name
	case *ast.Ident:
		return x.Name
	default:
		return "receiver"
	}
}

// Compare duplicate findings as a multiset, not against one maximum.
// A warning cannot grandfather a newly introduced hard violation.
func regressions(current, baseline Report) []Finding {
	type identity struct {
		rule, symbol, file string
		hard               bool
	}
	key := func(f Finding) identity {
		return identity{f.Rule, f.Symbol, f.File, f.Hard}
	}
	old := map[identity][]int{}
	for _, f := range baseline.Findings {
		k := key(f)
		old[k] = append(old[k], f.Value)
	}
	for k := range old {
		sort.Ints(old[k])
	}

	// Process larger findings first within each identity, preserving the
	// original report order for the returned evidence.
	order := make([]int, len(current.Findings))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool {
		return current.Findings[order[i]].Value > current.Findings[order[j]].Value
	})
	worse := make([]bool, len(order))
	for _, i := range order {
		f := current.Findings[i]
		k := key(f)
		values := old[k]
		if len(values) == 0 {
			worse[i] = true
			continue
		}
		last := len(values) - 1
		if f.Value > values[last] {
			worse[i] = true
			continue
		}
		old[k] = values[:last]
	}

	var result []Finding
	for i, f := range current.Findings {
		if worse[i] {
			result = append(result, f)
		}
	}
	return result
}

func markdown(r Report) string {
	var b strings.Builder
	fmt.Fprintf(
		&b,
		"# Architecture audit\n\nPackages: %d; import edges: %d; SCCs: %d; cycles: %d; functions: %d; resolved calls: %d; call candidates: %d; unresolved calls: %d; findings: %d; new/worse: %d.\n\n",
		len(r.Packages),
		len(r.Edges),
		len(r.Components),
		len(r.Cycles),
		r.FunctionGraph.Stats.Functions,
		r.FunctionGraph.Stats.ResolvedCalls,
		r.FunctionGraph.Stats.CandidateCalls,
		r.FunctionGraph.Stats.UnresolvedCalls,
		len(r.Findings),
		len(r.Regressions),
	)
	fmt.Fprintf(&b, "Build: GOOS=%s GOARCH=%s CGO_ENABLED=%s GOFLAGS=%q.\n\n", r.Build.GOOS, r.Build.GOARCH, r.Build.CGO_ENABLED, r.Build.GOFLAGS)
	b.WriteString("Metrics are source-level evidence, not proof of semantic equivalence. Resolved calls use Go type information; interface contract edges are not concrete runtime targets. Only the selected build is analyzed.\n\n")
	b.WriteString("| Package | Functions | Exports | Fan-in | Fan-out | SCC | Cyclic | Depth |\n|---|---:|---:|---:|---:|---:|:---:|---:|\n")
	for _, p := range r.Packages {
		fmt.Fprintf(&b, "| %s | %d | %d | %d | %d | %d | %t | %d |\n",
			p.Name, p.Functions, p.Exports, p.FanIn, p.FanOut, p.Component, p.Cyclic, p.Depth)
	}

	if len(r.Cycles) > 0 {
		b.WriteString("\n## Package dependency cycles\n\n")
		for _, cycle := range r.Cycles {
			fmt.Fprintf(&b, "- %s\n", strings.Join(cycle.Path, " -> "))
			for _, edge := range cycle.Edges {
				fmt.Fprintf(&b, "  - %s:%d imports %s\n", edge.File, edge.Line, edge.To)
			}
		}
	}

	fmt.Fprintf(&b, "\n## Function call graph\n\nResolved: %d; candidates: %d; unresolved: %d; external: %d.\n\n",
		len(r.FunctionGraph.Calls),
		len(r.FunctionGraph.Candidates),
		len(r.FunctionGraph.Unresolved),
		r.FunctionGraph.Stats.ExternalCalls,
	)
	fmt.Fprintf(&b, "Call-like sites: %d; builtins: %d; conversions: %d; untyped files: %d.\n\n",
		r.FunctionGraph.Stats.TotalSites, r.FunctionGraph.Stats.BuiltinCalls,
		r.FunctionGraph.Stats.Conversions, len(r.FunctionGraph.UntypedFiles))
	coverage := r.FunctionGraph.Coverage
	fmt.Fprintf(&b, "Active files: %d; generated excluded: %d; typed: %d; untyped: %d.\n\n",
		coverage.ActiveFiles, coverage.GeneratedFiles, coverage.TypedFiles, coverage.UntypedFiles)
	if total := r.FunctionGraph.Stats.TotalSites; total > 0 {
		fmt.Fprintf(&b, "Statically classified sites: %d/%d (%.1f%%).\n\n",
			coverage.StaticSites, total, 100*float64(coverage.StaticSites)/float64(total))
	}
	fmt.Fprintf(&b, "Dynamic sites: %d; SSA-matched: %d; SSA-enriched: %d; SSA-truncated: %d (possible targets only).\n\n",
		coverage.DynamicSites, coverage.SSAMatchedSites, coverage.SSAEnrichedSites, coverage.SSATruncatedSites)
	for _, reason := range coverage.UnresolvedReasons {
		fmt.Fprintf(&b, "- %s: %d\n", reason.Reason, reason.Count)
	}
	for _, file := range r.FunctionGraph.UntypedFiles {
		fmt.Fprintf(&b, "- Untyped source: %s\n", file)
	}
	const maxCallDetails = 100
	callLimit := len(r.FunctionGraph.Calls)
	if callLimit > maxCallDetails {
		callLimit = maxCallDetails
	}
	for i := 0; i < callLimit; i++ {
		call := r.FunctionGraph.Calls[i]
		fmt.Fprintf(&b, "- %s calls %s at %s:%d (%s)\n", call.From, call.To, call.File, call.Line, call.Kind)
	}
	if omitted := len(r.FunctionGraph.Calls) - callLimit; omitted > 0 {
		fmt.Fprintf(&b, "- ... %d additional resolved call edges are available in the JSON report.\n", omitted)
	}

	if len(r.FunctionGraph.Candidates) > 0 {
		b.WriteString("\n### Interface contracts (not concrete runtime targets)\n\n")
		candidateLimit := len(r.FunctionGraph.Candidates)
		if candidateLimit > maxCallDetails {
			candidateLimit = maxCallDetails
		}
		for i := 0; i < candidateLimit; i++ {
			call := r.FunctionGraph.Candidates[i]
			fmt.Fprintf(&b, "- %s dispatches through %s at %s:%d\n", call.From, call.To, call.File, call.Line)
		}
		if omitted := len(r.FunctionGraph.Candidates) - candidateLimit; omitted > 0 {
			fmt.Fprintf(&b, "- ... %d additional candidate edges are available in the JSON report.\n", omitted)
		}
	}

	if len(r.FunctionGraph.Unresolved) > 0 {
		b.WriteString("\n### Unresolved call sites\n\n")
		unresolvedLimit := len(r.FunctionGraph.Unresolved)
		if unresolvedLimit > 50 {
			unresolvedLimit = 50
		}
		for i := 0; i < unresolvedLimit; i++ {
			call := r.FunctionGraph.Unresolved[i]
			fmt.Fprintf(&b, "- %s: %s at %s:%d:%d — %s\n", call.From, call.Expression, call.File, call.Line, call.Column, call.Reason)
			if len(call.FlowTargets) > 0 {
				fmt.Fprintf(&b, "  - SSA possible targets: %s\n", strings.Join(call.FlowTargets, ", "))
			}
		}
		if omitted := len(r.FunctionGraph.Unresolved) - unresolvedLimit; omitted > 0 {
			fmt.Fprintf(&b, "- ... %d additional unresolved call sites are available in the JSON report.\n", omitted)
		}
	}

	b.WriteString("\n## Repeated mechanism observations\n\n")
	fmt.Fprintf(&b, "%d typed/syntactic sites; %d groups with multiple owners. Shared use does not establish duplicated behavior. Full sites in JSON.\n\n", len(r.Mechanisms.Sites), len(r.Mechanisms.Groups))
	for i, group := range r.Mechanisms.Groups {
		if i >= 100 {
			fmt.Fprintf(&b, "- ... %d additional groups in JSON.\n", len(r.Mechanisms.Groups)-i)
			break
		}
		fmt.Fprintf(&b, "- **%s** %s: %d sites, %d owners, %d packages\n", group.Category, group.Operation, group.Sites, group.Owners, len(group.Packages))
	}

	b.WriteString("\n## Structural and component overlap candidates\n\n")
	fmt.Fprintf(&b, "Identical body groups: %d; forwarding chains: %d; component operation overlaps: %d. Full evidence in JSON.\n\n", len(r.Structure.IdenticalBodies), len(r.Structure.ForwardChains), len(r.Structure.Overlap))
	for i, group := range r.Structure.IdenticalBodies {
		if i >= 30 {
			break
		}
		for _, member := range group.Members {
			fmt.Fprintf(&b, "- Body group %s: %s at %s:%d\n", group.Fingerprint[:12], member.Symbol, member.File, member.Line)
		}
	}
	for i, chain := range r.Structure.ForwardChains {
		if i >= 30 {
			break
		}
		var symbols []string
		for _, member := range chain.Members {
			symbols = append(symbols, member.Symbol)
		}
		fmt.Fprintf(&b, "- Forwarding chain (cycle=%t): %s\n", chain.Cycle, strings.Join(symbols, " -> "))
	}
	for i, overlap := range r.Structure.Overlap {
		if i >= 30 {
			break
		}
		fmt.Fprintf(&b, "- %s / %s: %d shared operations, %d / %d unique\n", overlap.Left, overlap.Right, len(overlap.Shared), len(overlap.LeftOnly), len(overlap.RightOnly))
	}

	b.WriteString("\n## End-to-end execution path candidates\n\n")
	execution := r.FunctionGraph.Execution
	fmt.Fprintf(&b, "Entries: %d; returned paths: %d; incomplete entries: %d; duplicate route groups: %d; repeated sequences: %d. Bounded SSA control-flow evidence, not runtime traces.\n\n", execution.Entries, execution.ReturnedPaths, execution.IncompleteEntries, len(execution.Groups), len(execution.Repeats))
	for i, group := range execution.Groups {
		if i >= 30 {
			break
		}
		fmt.Fprintf(&b, "- %s (%d distinct physical routes)\n", strings.Join(group.Operations, " -> "), len(group.Routes))
		for _, trace := range group.Routes {
			fmt.Fprintf(&b, "  - %s (possible dispatch=%t, opaque boundaries=%d)\n", trace.Entry, trace.Possible, trace.Opaque)
			for _, event := range trace.Events {
				fmt.Fprintf(&b, "    - %s at %s:%d:%d\n", event.Site.Owner, event.Site.File, event.Site.Line, event.Site.Column)
			}
		}
	}
	for i, repeat := range execution.Repeats {
		if i >= 30 {
			break
		}
		fmt.Fprintf(&b, "- Repeated sequence in %s: %s\n", repeat.Trace.Entry, strings.Join(repeat.Operations, " -> "))
	}

	b.WriteString("\n## Architecture review candidates (current build only)\n\n")
	fmt.Fprintf(&b, "%d candidates; not deletion proof or baseline gate findings. Tests and external consumers are outside scope.\n\n", len(r.Review))
	for i, finding := range r.Review {
		if i >= 100 {
			fmt.Fprintf(&b, "- ... %d additional candidates in JSON.\n", len(r.Review)-i)
			break
		}
		fmt.Fprintf(&b, "- **%s** %s:%d — %s: %s\n", finding.Rule, finding.File, finding.Line, finding.Symbol, finding.Evidence)
		for _, peer := range finding.Related {
			fmt.Fprintf(&b, "  - %s at %s:%d\n", peer.Symbol, peer.File, peer.Line)
		}
	}

	b.WriteString("\n## New or worsened findings\n\n")
	for _, f := range r.Regressions {
		fmt.Fprintf(&b, "- **%s** %s:%d — %s (%d / %d): %s\n",
			f.Rule, f.File, f.Line, f.Symbol, f.Value, f.Limit, f.Evidence)
	}
	return b.String()
}

func main() {
	root := flag.String("root", ".", "module root")
	base := flag.String("base", "", "baseline checkout directory")
	out := flag.String("output", "architecture-report", "report filename prefix")
	focus := flag.String("focus", "", "package path to render a focused source call-flow diagram")
	maxWorkflowNodes := flag.Int("max-workflow-nodes", 24, "maximum source files in the focused call-flow diagram (1..64)")
	gate := flag.Bool("gate", false, "fail on new hard violations")
	boundary := flag.Bool("core-plugin-boundary", false, "forbid root/src/internal imports of plugins")
	limits := Limits{}
	flag.IntVar(&limits.Complexity, "complexity", 15, "cyclomatic complexity warning")
	flag.IntVar(&limits.Lines, "lines", 100, "function length warning")
	flag.IntVar(&limits.Nesting, "nesting", 4, "nesting warning")
	flag.Parse()

	report, err := scan(*root, limits, *boundary, true)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}

	var baseline Report
	if *base != "" {
		baseline, err = scan(*base, limits, *boundary, false)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
	}
	report.Regressions = regressions(report, baseline)

	if err := ensureOutputDirectory(*out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	raw, err := json.MarshalIndent(report, "", "  ")
	if err == nil {
		err = os.WriteFile(*out+".json", append(raw, '\n'), 0644)
	}
	if err == nil {
		err = os.WriteFile(*out+".overview.mmd", []byte(architectureOverviewMermaid(report.Module, report.Packages, report.Edges)), 0644)
	}
	if err == nil && strings.TrimSpace(*focus) != "" {
		err = os.WriteFile(*out+".callflow.mmd", []byte(callFlowMermaid(report.Module, *focus, report.FunctionGraph, *maxWorkflowNodes)), 0644)
	}
	if err == nil {
		err = os.WriteFile(*out+".md", []byte(architectureMarkdown(report, *focus, *maxWorkflowNodes)), 0644)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}

	if *gate {
		for _, finding := range report.Regressions {
			if finding.Hard {
				os.Exit(1)
			}
		}
	}
}
