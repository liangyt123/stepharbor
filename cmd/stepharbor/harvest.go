package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const auditReportLimit = 64 << 20
const harvestLimit = 200

type catalogEntry struct {
	Kind          string   `json:"kind"`
	Name          string   `json:"name"`
	Package       string   `json:"package,omitempty"`
	Description   string   `json:"description"`
	NotFor        string   `json:"not_for,omitempty"`
	Status        string   `json:"status,omitempty"`
	Sources       []string `json:"sources,omitempty"`
	Modules       []string `json:"modules,omitempty"`
	Keywords      []string `json:"keywords"`
	Capabilities  []string `json:"capabilities,omitempty"`
	APIs          []string `json:"apis,omitempty"`
	Packages      []string `json:"packages,omitempty"`
	Documentation []string `json:"documentation"`
}

func readBoundedJSON(path string, limit int64, dst any) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return errors.New("expected a regular JSON file within the size limit")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return err
	}
	if int64(len(raw)) > limit {
		return errors.New("JSON file exceeds size limit")
	}
	return json.Unmarshal(raw, dst)
}

func loadCatalog(dir string) ([]catalogEntry, error) {
	var core struct {
		Version int
		Core    []catalogEntry
	}
	var plugins struct {
		Version int
		Plugins []catalogEntry
	}
	if err := readBoundedJSON(filepath.Join(dir, "src", "capabilities.json"), 1<<20, &core); err != nil {
		return nil, err
	}
	if err := readBoundedJSON(filepath.Join(dir, "plugins", "catalog.json"), 1<<20, &plugins); err != nil {
		return nil, err
	}
	if core.Version != 1 || plugins.Version != 1 || len(core.Core) == 0 || len(plugins.Plugins) == 0 {
		return nil, errors.New("unsupported or empty capability catalog")
	}
	for i := range core.Core {
		e := &core.Core[i]
		e.Kind = "core"
		e.Name = e.Package
	}
	for i := range plugins.Plugins {
		plugins.Plugins[i].Kind = "plugin"
	}
	return append(core.Core, plugins.Plugins...), nil
}

func selectedCatalog(ctx context.Context) (moduleInfo, []catalogEntry, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	raw, err := inspectGo(ctx, "", "list", "-mod=readonly", "-m", "-json", frameworkModule)
	if err != nil {
		return moduleInfo{}, nil, errors.New("cannot resolve pinned framework offline; run doctor and env setup")
	}
	m, err := decodeProjectModule(raw)
	if err != nil {
		return m, nil, err
	}
	if m.Dir == "" {
		return m, nil, errors.New("framework source not downloaded; run env setup")
	}
	entries, err := loadCatalog(m.Dir)
	return m, entries, err
}

// Use the existing curated indexes; matching is discovery, never API proof.
func searchCatalog(entries []catalogEntry, query string) []catalogEntry {
	type hit struct {
		entry catalogEntry
		score int
	}
	var hits []hit
	words := strings.Fields(strings.ToLower(query))
	for _, e := range entries {
		terms := []string{e.Name, e.Description}
		for _, fields := range [][]string{e.Keywords, e.Capabilities, e.APIs, e.Packages} {
			terms = append(terms, fields...)
		}
		haystack := strings.ToLower(strings.Join(terms, " "))
		score := 0
		for _, word := range words {
			if strings.Contains(haystack, word) {
				score++
			}
		}
		if score > 0 {
			hits = append(hits, hit{e, score})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		a, b := hits[i], hits[j]
		if a.score != b.score {
			return a.score > b.score
		}
		if a.entry.Kind != b.entry.Kind {
			return a.entry.Kind < b.entry.Kind
		}
		return a.entry.Name < b.entry.Name
	})
	result := make([]catalogEntry, 0, len(hits))
	for _, h := range hits {
		result = append(result, h.entry)
	}
	return result
}

// Project only existing audit evidence. No second source scanner or inferred
// equivalence. Raw evidence stays local, including private names and paths.
type auditProjection struct {
	Structure     *struct{ IdenticalBodies, Overlap, ForwardChains []json.RawMessage }
	Mechanisms    *struct{ Groups []json.RawMessage }
	FunctionGraph *struct {
		Execution *struct{ Groups, Repeats []json.RawMessage }
	}
}

type harvestCandidate struct {
	Kind         string          `json:"kind"`
	Evidence     json.RawMessage `json:"evidence"`
	CatalogHints []catalogEntry  `json:"catalog_hints"`
}

type harvestReport struct {
	Schema         int                `json:"schema"`
	CatalogVersion string             `json:"catalog_version"`
	Notice         string             `json:"notice"`
	Total          int                `json:"total"`
	Omitted        int                `json:"omitted"`
	Candidates     []harvestCandidate `json:"candidates"`
}

func catalogHints(entries []catalogEntry, evidence json.RawMessage) []catalogEntry {
	// An exact qualified package reference is a navigation hint only. Include
	// the separator after the package to avoid prefix collisions (rank/ranking).
	raw := string(evidence)
	matches := make([]catalogEntry, 0)
	for _, e := range entries {
		packages := e.Packages
		if e.Kind == "core" && e.Package != "." {
			packages = []string{e.Package}
		}
		for _, pkg := range packages {
			if pkg != "" && (strings.Contains(raw, `"`+frameworkModule+"/"+pkg+".") || strings.Contains(raw, `"`+frameworkModule+"/"+pkg+`"`)) {
				matches = append(matches, e)
				break
			}
		}
	}
	return matches
}

func scanHarvest(path string, m moduleInfo, entries []catalogEntry) (harvestReport, error) {
	r := harvestReport{Schema: 1, CatalogVersion: m.Version, Notice: "Local static review candidates only; may contain private identifiers. Catalog hints use the currently pinned dependency, not proof of the report's revision or semantic reuse. Do not publish this report.", Candidates: []harvestCandidate{}}
	var audit auditProjection
	if err := readBoundedJSON(path, auditReportLimit, &audit); err != nil {
		return r, err
	}
	if audit.Structure == nil || audit.Mechanisms == nil || audit.FunctionGraph == nil || audit.FunctionGraph.Execution == nil {
		return r, errors.New("not a supported architecture-audit JSON report")
	}
	for _, group := range []struct {
		kind     string
		evidence []json.RawMessage
	}{
		{"identical-body", audit.Structure.IdenticalBodies},
		{"execution-overlap", audit.FunctionGraph.Execution.Groups},
		{"component-overlap", audit.Structure.Overlap},
		{"execution-repeat", audit.FunctionGraph.Execution.Repeats},
		{"forward-chain", audit.Structure.ForwardChains},
		{"mechanism-group", audit.Mechanisms.Groups},
	} {
		r.Total += len(group.evidence)
		for _, e := range group.evidence {
			if len(r.Candidates) >= harvestLimit {
				break
			}
			r.Candidates = append(r.Candidates, harvestCandidate{group.kind, e, catalogHints(entries, e)})
		}
	}
	r.Omitted = r.Total - len(r.Candidates)
	return r, nil
}

func discovery(ctx context.Context, args []string) error {
	if len(args) != 2 || strings.TrimSpace(args[1]) == "" {
		return errors.New("usage: stepharbor search QUERY | stepharbor harvest scan REPORT.json")
	}
	m, entries, err := selectedCatalog(ctx)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if args[0] == "search" {
		return enc.Encode(struct {
			CatalogVersion string         `json:"catalog_version"`
			Matches        []catalogEntry `json:"matches"`
		}{m.Version, searchCatalog(entries, args[1])})
	}
	if args[0] != "scan" {
		return fmt.Errorf("unknown discovery command %q", args[0])
	}
	report, err := scanHarvest(args[1], m, entries)
	if err != nil {
		return err
	}
	return enc.Encode(report)
}
