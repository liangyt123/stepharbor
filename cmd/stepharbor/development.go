package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
)

const frameworkModule = "github.com/liangyt123/stepharbor"

type moduleInfo struct {
	Path    string
	Version string
	Dir     string
	Main    bool
	Replace *moduleInfo
}

// Separate the binary's own version from the dependency selected by each project.
func buildVersion() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		return info.Main.Version
	}
	return "unknown"
}

func goCommand(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Env = append(os.Environ(), "GOWORK=off")
	return cmd
}

func projectModule(ctx context.Context) (moduleInfo, error) {
	var m moduleInfo
	raw, err := goCommand(ctx, "list", "-m", "-json", frameworkModule).Output()
	if err != nil {
		return m, fmt.Errorf("resolve pinned dependency %s: %w; run go get with a reviewed version from the business module", frameworkModule, err)
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return m, err
	}
	if m.Path != frameworkModule || m.Main || m.Version == "" || m.Replace != nil {
		return m, errors.New("development commands require an independent module with a pinned StepHarbor dependency and no replace")
	}
	return m, nil
}

func projectRoot(ctx context.Context) (string, error) {
	raw, err := goCommand(ctx, "env", "GOMOD").Output()
	if err != nil {
		return "", err
	}
	path := strings.TrimSpace(string(raw))
	if !filepath.IsAbs(path) || filepath.Base(path) != "go.mod" {
		return "", errors.New("run from a Go module; initialize go.mod first")
	}
	return filepath.Dir(path), nil
}

func development(ctx context.Context, args []string) error {
	if args[0] != "audit" && len(args) != 1 {
		return fmt.Errorf("%s does not accept arguments", args[0])
	}
	switch args[0] {
	case "version":
		fmt.Printf("stepharbor %s (%s/%s, %s)\n", buildVersion(), runtime.GOOS, runtime.GOARCH, runtime.Version())
		return nil
	case "doctor":
		fmt.Printf("CLI: %s (%s/%s)\n", buildVersion(), runtime.GOOS, runtime.GOARCH)
		for _, name := range []string{"go", "git"} {
			path, err := exec.LookPath(name)
			if err != nil {
				fmt.Printf("%s: not found\n", name)
			} else {
				fmt.Printf("%s: %s\n", name, path)
			}
		}
		m, err := projectModule(ctx)
		if err != nil {
			return err
		}
		fmt.Printf("Framework: %s\n", m.Version)
		return nil
	case "init":
		root, err := projectRoot(ctx)
		if err != nil {
			return err
		}
		m, err := projectModule(ctx)
		if err != nil {
			return err
		}
		if m.Dir == "" {
			return errors.New("framework source is not downloaded; run go mod download github.com/liangyt123/stepharbor")
		}
		return installGuidance(root, m)
	case "audit":
		root, err := projectRoot(ctx)
		if err != nil {
			return err
		}
		m, err := projectModule(ctx)
		if err != nil {
			return err
		}
		cmd := goCommand(ctx, append([]string{"run", frameworkModule + "/tools/architecture-audit@" + m.Version, "-root", root}, args[1:]...)...)
		cmd.Dir = root
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		return cmd.Run()
	default:
		return errors.New("unknown development command")
	}
}
