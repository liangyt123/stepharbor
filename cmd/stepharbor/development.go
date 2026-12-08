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

// releaseVersion is set by the release workflow for a native binary built
// from a checkout. go install at a module version uses Go build metadata.
var releaseVersion string

// Separate the binary's own version from the dependency selected by each project.
func buildVersion() string {
	if releaseVersion != "" {
		return releaseVersion
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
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
	return decodeProjectModule(raw)
}

func decodeProjectModule(raw []byte) (moduleInfo, error) {
	var m moduleInfo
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
	if args[0] != "audit" && args[0] != "init" && len(args) != 1 {
		return fmt.Errorf("%s does not accept arguments", args[0])
	}
	switch args[0] {
	case "version":
		fmt.Printf("stepharbor %s (%s/%s, %s)\n", buildVersion(), runtime.GOOS, runtime.GOARCH, runtime.Version())
		return nil
	case "init":
		machine := len(args) == 2 && args[1] == "--json"
		if len(args) != 1 && !machine {
			return errors.New("usage: stepharbor init [--json]")
		}
		root, err := projectRoot(ctx)
		if err != nil {
			return guidanceFailure("PROJECT_MODULE_INVALID", "preflight", "go.mod", "Cannot resolve the business module", "Initialize the Go module and run doctor", true, err)
		}
		m, err := projectModule(ctx)
		if err != nil || m.Dir == "" {
			return guidanceFailure("SKILL_SOURCE_INVALID", "preflight", skillPath, "Cannot resolve the pinned framework source", "Run doctor and env setup", true, err)
		}
		if err := installGuidance(root, m); err != nil {
			return err
		}
		if machine {
			return json.NewEncoder(os.Stdout).Encode(map[string]any{"schema": 1, "status": "ok", "framework": m.Version, "completed": []string{"skill", "agents_navigation"}})
		}
		fmt.Printf("StepHarbor guidance ready for %s; review the Git diff\n", m.Version)
		return nil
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
