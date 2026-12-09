package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func goDocBlocks(raw string) []string {
	var blocks []string
	for _, tail := range strings.Split(raw, "```go\n")[1:] {
		body, _, ok := strings.Cut(tail, "\n```")
		if !ok {
			return nil
		}
		blocks = append(blocks, body)
	}
	return blocks
}

// Compile the actual documented fragments, supplying only the domain inputs
// and enclosing functions omitted by the guide. Never execute these fragments.
func TestPublicGuideGoExamplesCompile(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	const appImports = `package examples
import (
    "context"
    "github.com/liangyt123/stepharbor"
    "github.com/liangyt123/stepharbor/src/workflow"
    "github.com/liangyt123/stepharbor/src/dag"
    recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
    "github.com/liangyt123/stepharbor/plugins/storage/preset"
)
type Order struct{}
`
	const extensionImports = `package examples
import (
    "log"
    "time"
    "github.com/liangyt123/stepharbor"
    "github.com/liangyt123/stepharbor/plugins/storage/sqlite"
    "github.com/liangyt123/stepharbor/plugins/codec/record"
    "github.com/liangyt123/stepharbor/src/worker"
    "github.com/liangyt123/stepharbor/src/middleware"
    "github.com/liangyt123/stepharbor/src/recovery"
    "github.com/liangyt123/stepharbor/src/lifecycle"
)
`
	type fragment struct{ before, after string }
	app := []fragment{
		{"func modes(ctx context.Context, plan *workflow.Plan[int,int], input int) {", "_, _, _ = result, err, app\n}"},
		{"func submit(ctx context.Context, handle *stepharbor.Handle[Order,Order], first, second Order) {", "_ = err\n}"},
		{"func flow(app *stepharbor.App, validate, prepare func(context.Context, Order) (Order,error)) {", "_, _ = handle, err\n}"},
		{"func graph(ctx context.Context, app *stepharbor.App) {", "_, _ = result, err\n}"},
	}
	extension := []fragment{
		{"func observe() error {", "_ = cfg\nreturn nil\n}"},
		{"func workerPolicy(cfg *stepharbor.Config) {", "}"},
		{"func component(app *stepharbor.App, op lifecycle.Managed) error {", "return nil\n}"},
	}
	for _, guide := range []struct {
		name, header string
		fragments    []fragment
	}{
		{"APPLICATION", appImports, app},
		{"EXTENSIONS", extensionImports, extension},
	} {
		for _, lang := range []string{"", ".zh-CN"} {
			name := guide.name + lang + ".md"
			t.Run(name, func(t *testing.T) {
				raw, err := os.ReadFile(filepath.Join(root, "docs", name))
				if err != nil {
					t.Fatal(err)
				}
				blocks := goDocBlocks(string(raw))
				if len(blocks) != len(guide.fragments) {
					t.Fatalf("%s has %d Go blocks, expected %d; supply a compile context for each", name, len(blocks), len(guide.fragments))
				}
				var source strings.Builder
				source.WriteString(guide.header)
				for i, body := range blocks {
					f := guide.fragments[i]
					fmt.Fprintf(&source, "\n%s\n%s\n%s\n", f.before, body, f.after)
				}
				path := filepath.Join(t.TempDir(), "examples.go")
				if err := os.WriteFile(path, []byte(source.String()), 0600); err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
				defer cancel()
				cmd := exec.CommandContext(ctx, "go", "test", "-mod=readonly", "-run", "^$", path)
				cmd.Dir, cmd.Env = root, append(os.Environ(), "GOWORK=off")
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("compile %s: %v\n%s", name, err, out)
				}
			})
		}
	}
}
