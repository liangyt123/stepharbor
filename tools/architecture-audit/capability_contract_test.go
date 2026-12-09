package main

import (
	"encoding/json"
	"go/ast"
	"go/types"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/tools/go/packages"
)

// Validate the indexed public names against compiler-selected declarations,
// including generic named types and methods. This is not a semantic check.
func indexedAPI(pkg *types.Package, name string) bool {
	parts := strings.Split(name, ".")
	if len(parts) > 2 || !ast.IsExported(parts[0]) {
		return false
	}
	obj := pkg.Scope().Lookup(parts[0])
	if obj == nil {
		return false
	}
	if len(parts) == 1 {
		return true
	}
	if _, ok := obj.(*types.TypeName); !ok || !ast.IsExported(parts[1]) {
		return false
	}
	for _, typ := range []types.Type{obj.Type(), types.NewPointer(obj.Type())} {
		if sel := types.NewMethodSet(typ).Lookup(nil, parts[1]); sel != nil {
			return true
		}
	}
	return false
}

func TestIndexedPublicAPIs(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(root, "src/capabilities.json"))
	if err != nil {
		t.Fatal(err)
	}
	var index struct {
		Core []struct {
			Package string
			APIs    []string
		}
	}
	if err := json.Unmarshal(raw, &index); err != nil {
		t.Fatal(err)
	}
	const module = "github.com/liangyt123/stepharbor"
	wanted := map[string][]string{}
	var patterns []string
	for _, entry := range index.Core {
		if len(entry.APIs) == 0 {
			continue
		}
		path := module
		if entry.Package != "." {
			path += "/" + entry.Package
		}
		wanted[path] = entry.APIs
		patterns = append(patterns, path)
	}
	if len(patterns) == 0 {
		t.Fatal("no indexed public API hints")
	}
	pkgs, err := packages.Load(&packages.Config{
		Dir: root, Mode: packages.LoadTypes,
		Env:        append(os.Environ(), "GOWORK=off", "GOPACKAGESDRIVER=off"),
		BuildFlags: []string{"-mod=readonly"},
	}, patterns...)
	if err != nil {
		t.Fatal(err)
	}
	for _, pkg := range pkgs {
		if len(pkg.Errors) != 0 || pkg.IllTyped || pkg.Types == nil {
			t.Errorf("cannot type-check %s: %v", pkg.PkgPath, pkg.Errors)
			continue
		}
		for _, name := range wanted[pkg.PkgPath] {
			if !indexedAPI(pkg.Types, name) {
				t.Errorf("stale public API hint: %s.%s", pkg.PkgPath, name)
			}
		}
		delete(wanted, pkg.PkgPath)
	}
	for path := range wanted {
		t.Errorf("indexed package not loaded: %s", path)
	}
}
