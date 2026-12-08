package main

import (
	"go/parser"
	"io/fs"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestExamplesUseBackendSpecificStorageFactories(t *testing.T) {
	root := filepath.Join("..", "..", "examples")
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || filepath.Ext(path) != ".go" {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, spec := range file.Imports {
			importPath, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			if strings.HasSuffix(importPath, "/plugins/storage/application") ||
				strings.HasSuffix(importPath, "/plugins/storage/preset") {
				t.Errorf("%s imports combined storage package %q; select a backend factory directly", path, importPath)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
