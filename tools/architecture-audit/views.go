package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type architectureLayer struct {
	ID       string
	Label    string
	Packages int
}

type layerDependency struct {
	From  string
	To    string
	Count int
}

func ensureOutputDirectory(prefix string) error {
	dir := filepath.Dir(prefix)
	if dir == "." || dir == "" {
		return nil
	}
	return os.MkdirAll(dir, 0755)
}

func packageLayer(module, pkg string) (string, string) {
	rel := strings.TrimPrefix(strings.TrimPrefix(pkg, module), "/")
	if rel == "" {
		return "root", "Public facade"
	}
	switch strings.Split(rel, "/")[0] {
	case "src":
		return "core", "Core runtime"
	case "plugins":
		return "plugins", "Optional plugins"
	case "examples":
		return "examples", "Business examples"
	case "tools", "cmd":
		return "tools", "Developer tools"
	case "internal":
		return "internal", "Internal packages"
	case "testdata":
		return "fixtures", "Consumer fixtures"
	default:
		return "other", "Other packages"
	}
}

// architectureOverviewMermaid is rebuilt from the selected Go build's import
// graph. Arrows point from the importing package to its imported dependency.
func architectureOverviewMermaid(module string, packages []Package, edges []Edge) string {
	layers := map[string]*architectureLayer{}
	packageLayerID := map[string]string{}
	order := []string{"root", "core", "plugins", "examples", "tools", "internal", "fixtures", "other"}
	for _, pkg := range packages {
		id, label := packageLayer(module, pkg.Name)
		packageLayerID[pkg.Name] = id
		if layers[id] == nil {
			layers[id] = &architectureLayer{ID: id, Label: label}
		}
		layers[id].Packages++
	}
	type pair struct{ from, to string }
	seen := map[pair]bool{}
	counts := map[pair]int{}
	for _, edge := range edges {
		from, fromOK := packageLayerID[edge.From]
		to, toOK := packageLayerID[edge.To]
		if !fromOK || !toOK || from == to {
			continue
		}
		key := pair{edge.From, edge.To}
		if !seen[key] {
			seen[key] = true
			counts[pair{from, to}]++
		}
	}
	var deps []layerDependency
	for key, count := range counts {
		deps = append(deps, layerDependency{From: key.from, To: key.to, Count: count})
	}
	sort.Slice(deps, func(i, j int) bool {
		if deps[i].From != deps[j].From {
			return deps[i].From < deps[j].From
		}
		return deps[i].To < deps[j].To
	})
	var b strings.Builder
	b.WriteString("%% Generated from active Go package imports. Arrows: importer -> imported layer.\n")
	b.WriteString("flowchart LR\n")
	for _, id := range order {
		if layer := layers[id]; layer != nil {
			fmt.Fprintf(&b, "  %s[\"%s (%d packages)\"]\n", id, layer.Label, layer.Packages)
		}
	}
	for _, dep := range deps {
		fmt.Fprintf(&b, "  %s -->|\"%d package pairs\"| %s\n", dep.From, dep.Count, dep.To)
	}
	if len(layers) == 0 {
		b.WriteString("  empty[\"No active Go packages\"]\n")
	}
	return b.String()
}

func focusPrefix(module, focus string) string {
	focus = strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(focus)), "./")
	if focus == "" {
		return ""
	}
	if focus == module || strings.HasPrefix(focus, module+"/") {
		return focus
	}
	return strings.TrimRight(module, "/") + "/" + strings.TrimLeft(focus, "/")
}

func callFlowMermaid(module, focus string, graph FunctionGraph, maxNodes int) string {
	prefix := focusPrefix(module, focus)
	if prefix == "" {
		return "flowchart LR\n  missing[\"Pass -focus to select a package scope\"]\n"
	}
	if maxNodes < 1 {
		maxNodes = 1
	}
	if maxNodes > 64 {
		maxNodes = 64
	}
	fileOf := map[string]string{}
	fileFunctions := map[string]int{}
	fileNames := map[string][]string{}
	entry := map[string]bool{}
	for _, fn := range graph.Functions {
		if fn.Package != prefix && !strings.HasPrefix(fn.Package, prefix+"/") {
			continue
		}
		if len(fn.Locations) == 0 {
			continue
		}
		file := filepath.ToSlash(fn.Locations[0].File)
		fileOf[fn.ID] = file
		fileFunctions[file]++
		if fn.Kind == "function" || fn.Kind == "method" {
			fileNames[file] = append(fileNames[file], fn.Name)
		}
		if fn.Name == "main" {
			entry[file] = true
		}
	}
	if len(fileFunctions) == 0 {
		return fmt.Sprintf("flowchart LR\n  missing[\"No typed functions found under %s\"]\n", prefix)
	}
	type pair struct{ from, to string }
	type counts struct{ typed, possible int }
	edges := map[pair]counts{}
	add := func(fromID, toID string, possible bool) {
		from, okFrom := fileOf[fromID]
		to, okTo := fileOf[toID]
		if !okFrom || !okTo || from == to {
			return
		}
		key := pair{from, to}
		value := edges[key]
		if possible {
			value.possible++
		} else {
			value.typed++
		}
		edges[key] = value
	}
	for _, edge := range graph.Calls {
		add(edge.From, edge.To, false)
	}
	for _, edge := range graph.Candidates {
		add(edge.From, edge.To, true)
	}
	scores := map[string]int{}
	for key, value := range edges {
		score := value.typed + value.possible
		scores[key.from] += score
		scores[key.to] += score
	}
	type rankedFile struct {
		name  string
		score int
	}
	var ranked []rankedFile
	for file := range fileFunctions {
		sort.Strings(fileNames[file])
		score := scores[file]
		if entry[file] {
			score += 1000000
		}
		ranked = append(ranked, rankedFile{file, score})
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].score != ranked[j].score {
			return ranked[i].score > ranked[j].score
		}
		return ranked[i].name < ranked[j].name
	})
	omitted := max(0, len(ranked)-maxNodes)
	if omitted > 0 {
		ranked = ranked[:maxNodes]
	}
	included := map[string]bool{}
	for _, item := range ranked {
		included[item.name] = true
	}
	sort.Slice(ranked, func(i, j int) bool { return ranked[i].name < ranked[j].name })
	ids := map[string]string{}
	var b strings.Builder
	b.WriteString("%% Generated from go/types-resolved source calls, grouped by source file. Not a runtime DAG.\n")
	b.WriteString("flowchart LR\n")
	for i, item := range ranked {
		ids[item.name] = fmt.Sprintf("f%d", i)
		label := fmt.Sprintf("%s (%d functions)", item.name, fileFunctions[item.name])
		names := fileNames[item.name]
		if len(names) > 0 {
			visible := names[:min(3, len(names))]
			label += " - " + strings.Join(visible, ", ")
			if len(names) > len(visible) {
				label += fmt.Sprintf(" +%d", len(names)-len(visible))
			}
		}
		fmt.Fprintf(&b, "  f%d[\"%s\"]\n", i, label)
	}
	var keys []pair
	for key := range edges {
		if included[key.from] && included[key.to] {
			keys = append(keys, key)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		a := edges[keys[i]].typed + edges[keys[i]].possible
		b := edges[keys[j]].typed + edges[keys[j]].possible
		if a != b {
			return a > b
		}
		if keys[i].from != keys[j].from {
			return keys[i].from < keys[j].from
		}
		return keys[i].to < keys[j].to
	})
	omittedEdges := max(0, len(keys)-48)
	if omittedEdges > 0 {
		keys = keys[:48]
	}
	for _, key := range keys {
		value := edges[key]
		if value.typed > 0 {
			fmt.Fprintf(&b, "  %s -->|\"%d typed calls\"| %s\n", ids[key.from], value.typed, ids[key.to])
		}
		if value.possible > 0 {
			fmt.Fprintf(&b, "  %s -.->|\"%d possible interface calls\"| %s\n", ids[key.from], value.possible, ids[key.to])
		}
	}
	if omitted > 0 || omittedEdges > 0 {
		fmt.Fprintf(&b, "  truncated[\"Bounded view: %d source files and %d file edges omitted\"]\n", omitted, omittedEdges)
	}
	return b.String()
}

func focusFile(file, focus string) bool {
	focus = strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(focus)), "./")
	file = filepath.ToSlash(file)
	return focus == "" || file == focus || strings.HasPrefix(file, strings.TrimRight(focus, "/")+"/")
}

func architectureMarkdown(r Report, focus string, maxNodes int) string {
	var b strings.Builder
	fence := strings.Repeat(string(rune(96)), 3)
	b.WriteString(markdown(r))
	b.WriteString("\n## Source-derived architecture overview\n\n")
	b.WriteString("This diagram is regenerated from the selected Go build on every audit. The Go package loader selects active source files; AST import declarations form the package graph. The overview collapses package edges into repository layers. Arrows point from importer to dependency. Same-layer edges and exact evidence remain in the JSON report.\n\n")
	fmt.Fprintf(&b, "%smermaid\n%s%s\n", fence, architectureOverviewMermaid(r.Module, r.Packages, r.Edges), fence)
	if focus == "" {
		b.WriteString("\nFor a focused source call-flow view, rerun with -focus path/inside/module. The tool writes a .callflow.mmd file.\n")
		return b.String()
	}
	fmt.Fprintf(&b, "\n## Focused source call-flow view: %s\n\n", focus)
	b.WriteString("Functions are grouped by source file; arrows aggregate typed cross-file calls. Dashed arrows are interface-contract candidates, not concrete runtime targets. This is a source navigation aid, not the actual business workflow, runtime execution order, or dynamically generated DAG. Runtime data and branch feasibility are not inferred.\n\n")
	fmt.Fprintf(&b, "%smermaid\n%s%s\n", fence, callFlowMermaid(r.Module, focus, r.FunctionGraph, maxNodes), fence)
	b.WriteString("\n### Focused review candidates\n\n")
	count := 0
	for _, finding := range r.Findings {
		if !focusFile(finding.File, focus) {
			continue
		}
		fmt.Fprintf(&b, "- %s %s:%d — %s (%d; threshold %d): %s\n", finding.Rule, finding.File, finding.Line, finding.Symbol, finding.Value, finding.Limit, finding.Evidence)
		count++
		if count >= 30 {
			b.WriteString("- Additional findings remain in the JSON report.\n")
			break
		}
	}
	for _, finding := range r.Review {
		if !focusFile(finding.File, focus) {
			continue
		}
		fmt.Fprintf(&b, "- Review only: %s %s:%d — %s: %s\n", finding.Rule, finding.File, finding.Line, finding.Symbol, finding.Evidence)
		count++
		if count >= 30 {
			b.WriteString("- Additional review candidates remain in the JSON report.\n")
			break
		}
	}
	if count == 0 {
		b.WriteString("No threshold or structural review candidates were found in this scope. This does not prove the business workflow is correct or optimally designed.\n")
	}
	b.WriteString("\nComplexity, forwarding, overlap and reachability findings are review candidates, not automatic refactoring instructions. Preserve business invariants, transaction boundaries, idempotency, cancellation and recovery semantics when considering changes.\n")
	return b.String()
}
