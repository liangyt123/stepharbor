package main

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/tools/go/packages"
)

type BuildConfig struct {
	GOOS        string
	GOARCH      string
	CGO_ENABLED string
	GOFLAGS     string
}

type sourceFile struct {
	rel       string
	pkg       string
	file      *ast.File
	fset      *token.FileSet
	info      *types.Info
	generated bool
}

// The Go toolchain chooses files, including filename constraints, build tags,
// cgo and GOFLAGS. Never union files from mutually exclusive builds.
func loadSourceFiles(root, module string, typed bool) ([]sourceFile, BuildConfig, error) {
	var build BuildConfig
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, build, err
	}
	env := append(os.Environ(), "GOWORK=off", "GOPACKAGESDRIVER=off")
	cmd := exec.Command("go", "env", "-json", "GOOS", "GOARCH", "CGO_ENABLED", "GOFLAGS")
	cmd.Dir, cmd.Env = root, env
	raw, err := cmd.Output()
	if err != nil {
		return nil, build, fmt.Errorf("audit: go env: %w", err)
	}
	if err := json.Unmarshal(raw, &build); err != nil {
		return nil, build, err
	}
	mode := packages.NeedName | packages.NeedFiles | packages.NeedCompiledGoFiles
	if typed {
		mode |= packages.NeedTypes | packages.NeedSyntax | packages.NeedTypesInfo
	}
	fset := token.NewFileSet()
	pkgs, err := packages.Load(&packages.Config{Dir: root, Env: env, Mode: mode, Fset: fset}, "./...")
	if err != nil {
		return nil, build, fmt.Errorf("audit: load packages: %w", err)
	}
	var sources []sourceFile
	for _, pkg := range pkgs {
		if len(pkg.Errors) != 0 {
			return nil, build, fmt.Errorf("audit: %s: %s", pkg.PkgPath, pkg.Errors[0])
		}
		if !withinModule(pkg.PkgPath, module) {
			return nil, build, fmt.Errorf("audit: unexpected package %s outside module %s", pkg.PkgPath, module)
		}
		if typed && pkg.IllTyped {
			return nil, build, fmt.Errorf("audit: incomplete type information for %s", pkg.PkgPath)
		}
		if typed && pkg.TypesInfo == nil && len(pkg.GoFiles) != 0 {
			return nil, build, fmt.Errorf("audit: missing type information for %s", pkg.PkgPath)
		}
		syntax := make(map[string]*ast.File, len(pkg.Syntax))
		for _, file := range pkg.Syntax {
			name := fset.PositionFor(file.Pos(), false).Filename
			syntax[filepath.Clean(name)] = file
		}
		for _, name := range pkg.GoFiles {
			rel, err := filepath.Rel(root, name)
			if err != nil {
				return nil, build, err
			}
			if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return nil, build, fmt.Errorf("audit: source outside module: %s", name)
			}
			file, info := syntax[filepath.Clean(name)], pkg.TypesInfo
			if file == nil {
				// Cgo can replace original source with compiler-generated
				// files. Keep its source evidence, but do not invent types.
				file, err = parser.ParseFile(fset, name, nil, parser.ParseComments)
				if err != nil {
					return nil, build, err
				}
				info = nil
			}
			sources = append(sources, sourceFile{
				rel: filepath.ToSlash(rel), pkg: pkg.PkgPath, file: file,
				fset: fset, info: info, generated: ast.IsGenerated(file),
			})
		}
	}
	sort.Slice(sources, func(i, j int) bool { return sources[i].rel < sources[j].rel })
	return sources, build, nil
}

func withinModule(path, module string) bool {
	return path == module || strings.HasPrefix(path, module+"/")
}
