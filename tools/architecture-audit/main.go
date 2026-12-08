package main

import (
	"encoding/json"
	"flag"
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

type Finding struct {
	Rule string
	Symbol string
	File string
	Line int
	Value int
	Limit int
	Evidence string
	Hard bool
}

type Edge struct {
	From string
	To string
	File string
	Line int
}

type Package struct {
	Name string
	Functions int
	Exports int
	FanIn int
	FanOut int
	Depth int
}

type Report struct {
	Packages []Package
	Edges []Edge
	Findings []Finding
	Regressions []Finding
}

type Limits struct {
	Complexity int
	Lines int
	Nesting int
}

func measure(body *ast.BlockStmt) (complexity, nesting int) {
	complexity = 1
	depth := 0
	var stack []bool
	ast.Inspect(body, func(n ast.Node) bool {
		if n == nil {
			last := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if last {
				depth--
			}
			return true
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
	return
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

func scan(root string, limits Limits, boundary bool) (Report, error) {
	var report Report
	module, err := moduleName(root)
	if err != nil {
		return report, err
	}
	packages := map[string]*Package{}
	imports := map[string]map[string]bool{}
	fset := token.NewFileSet()
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if path != root && (strings.HasPrefix(entry.Name(), ".") || entry.Name() == "vendor" || entry.Name() == "testdata") {
				return filepath.SkipDir
			}
			if path != root {
				if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		f, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
		if err != nil {
			return err
		}
		if ast.IsGenerated(f) {
			return nil
		}
		pkg := module
		if dir := filepath.ToSlash(filepath.Dir(rel)); dir != "." {
			pkg += "/" + dir
		}
		p := packages[pkg]
		if p == nil {
			p = &Package{Name: pkg}
			packages[pkg] = p
			imports[pkg] = map[string]bool{}
		}
		for _, imp := range f.Imports {
			target, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				return err
			}
			if target != module && !strings.HasPrefix(target, module+"/") {
				continue
			}
			imports[pkg][target] = true
			line := fset.Position(imp.Pos()).Line
			report.Edges = append(report.Edges, Edge{pkg, target, rel, line})
			core := pkg == module || strings.HasPrefix(pkg, module+"/src/") || strings.HasPrefix(pkg, module+"/internal/")
			if boundary && core && strings.HasPrefix(target, module+"/plugins/") {
				report.Findings = append(report.Findings, Finding{"core-plugin", pkg+" -> "+target, rel, line, 1, 0, "Core directly imports a concrete plugin", true})
			}
		}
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
				symbol := pkg+"."+d.Name.Name
				if d.Recv != nil {
					receiver := d.Recv.List[0].Type
					symbol = pkg+"."+receiverName(receiver)+"."+d.Name.Name
				}
				line := fset.Position(d.Pos()).Line
				c, n := measure(d.Body)
				lines := fset.Position(d.End()).Line-line+1
				for _, metric := range []struct{ name string; value, limit int }{
					{"complexity", c, limits.Complexity}, {"function-lines", lines, limits.Lines}, {"nesting", n, limits.Nesting},
				} {
					if metric.value > metric.limit {
						report.Findings = append(report.Findings, Finding{metric.name, symbol, rel, line, metric.value, metric.limit, "AST threshold exceeded; review before splitting", false})
					}
				}
				if len(d.Body.List) == 1 {
					if ret, ok := d.Body.List[0].(*ast.ReturnStmt); ok && len(ret.Results) == 1 {
						if _, ok := ret.Results[0].(*ast.CallExpr); ok && d.Name.IsExported() {
							report.Findings = append(report.Findings, Finding{"forwarder", symbol, rel, line, 1, 0, "Single return of a call; may be a useful semantic facade", false})
						}
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		return report, err
	}
	graphMetrics(packages, imports)
	for _, p := range packages {
		report.Packages = append(report.Packages, *p)
	}
	sort.Slice(report.Packages, func(i,j int) bool { return report.Packages[i].Name < report.Packages[j].Name })
	return report, nil
}

func receiverName(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.StarExpr:
		return receiverName(x.X)
	case *ast.IndexExpr:
		return receiverName(x.X)
	case *ast.IndexListExpr:
		return receiverName(x.X)
	case *ast.Ident:
		return x.Name
	default:
		return "receiver"
	}
}

// Depth is the longest simple internal import path. A back edge is cut;
// this source inventory may include mutually exclusive build-tag variants.
func graphMetrics(packages map[string]*Package, imports map[string]map[string]bool) {
	for from, targets := range imports {
		for to := range targets {
			if p := packages[to]; p != nil {
				p.FanIn++
				packages[from].FanOut++
			}
		}
	}
	var depth func(string, map[string]bool) int
	depth = func(name string, visiting map[string]bool) int {
		if visiting[name] {
			return 0
		}
		visiting[name] = true
		best := 0
		for target := range imports[name] {
			if packages[target] != nil && !visiting[target] {
				if d := 1+depth(target, visiting); d > best {
					best = d
				}
			}
		}
		delete(visiting,name)
		return best
	}
	for name,p := range packages {
		p.Depth = depth(name, map[string]bool{})
	}
}

func regressions(current, baseline Report) []Finding {
	key := func(f Finding) string { return f.Rule+"|"+f.Symbol+"|"+f.File }
	old := map[string]int{}
	for _, f := range baseline.Findings {
		if f.Value > old[key(f)] {
			old[key(f)] = f.Value
		}
	}
	var result []Finding
	for _, f := range current.Findings {
		if f.Value > old[key(f)] {
			result = append(result,f)
		}
	}
	return result
}

func markdown(r Report) string {
	var b strings.Builder
	fmt.Fprintf(&b,"# Architecture audit\n\nPackages: %d; import edges: %d; findings: %d; new/worse: %d.\n\n",len(r.Packages),len(r.Edges),len(r.Findings),len(r.Regressions))
	b.WriteString("Metrics are source-level estimates, not proof of semantic equivalence. Forwarders and complexity are review candidates.\n\n")
	b.WriteString("| Package | Functions | Exports | Fan-in | Fan-out | Depth |\n|---|---:|---:|---:|---:|---:|\n")
	for _,p := range r.Packages {
		fmt.Fprintf(&b,"| %s | %d | %d | %d | %d | %d |\n",p.Name,p.Functions,p.Exports,p.FanIn,p.FanOut,p.Depth)
	}
	b.WriteString("\n## New or worsened findings\n\n")
	for _,f := range r.Regressions {
		fmt.Fprintf(&b,"- **%s** %s:%d — %s (%d / %d): %s\n",f.Rule,f.File,f.Line,f.Symbol,f.Value,f.Limit,f.Evidence)
	}
	return b.String()
}

func main() {
	root := flag.String("root",".","module root")
	base := flag.String("base","","baseline checkout directory")
	out := flag.String("output","architecture-report","report filename prefix")
	gate := flag.Bool("gate",false,"fail on new hard violations")
	boundary := flag.Bool("core-plugin-boundary",false,"forbid root/src/internal imports of plugins")
	limits := Limits{}
	flag.IntVar(&limits.Complexity,"complexity",15,"cyclomatic complexity warning")
	flag.IntVar(&limits.Lines,"lines",100,"function length warning")
	flag.IntVar(&limits.Nesting,"nesting",4,"nesting warning")
	flag.Parse()
	r,err := scan(*root,limits,*boundary)
	if err != nil {
		fmt.Fprintln(os.Stderr,err)
		os.Exit(2)
	}
	var baseline Report
	if *base != "" {
		baseline,err = scan(*base,limits,*boundary)
		if err != nil {
			fmt.Fprintln(os.Stderr,err)
			os.Exit(2)
		}
	}
	r.Regressions = regressions(r,baseline)
	raw,err := json.MarshalIndent(r,"","  ")
	if err == nil {
		err = os.WriteFile(*out+".json",append(raw,'\n'),0644)
	}
	if err == nil {
		err = os.WriteFile(*out+".md",[]byte(markdown(r)),0644)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr,err)
		os.Exit(2)
	}
	if *gate {
		for _,f := range r.Regressions {
			if f.Hard {
				os.Exit(1)
			}
		}
	}
}
