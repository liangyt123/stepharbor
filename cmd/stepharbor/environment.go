package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

const environmentUsage = `Usage: stepharbor env [check|export|setup] [--profile cli|development|build|contribute|serve] [--require TOOL] [--json]
       stepharbor doctor [--profile PROFILE] [--require TOOL] [--json]
Inspection is offline and read-only with respect to project configuration.
setup explicitly downloads the pinned framework module; it does not install system software.`

type environmentCheck struct {
	Name     string `json:"name"`
	Status   string `json:"status"`
	Required bool   `json:"required"`
	Detail   string `json:"detail"`
}

type environmentReport struct {
	Schema  int                `json:"schema"`
	CLI     string             `json:"cli"`
	OS      string             `json:"os"`
	Arch    string             `json:"arch"`
	Profile string             `json:"profile"`
	Checks  []environmentCheck `json:"checks"`
}

func (r *environmentReport) add(name, status string, required bool, detail string) {
	r.Checks = append(r.Checks, environmentCheck{name, status, required, detail})
}

func (r environmentReport) ready() bool {
	for _, c := range r.Checks {
		if c.Required && c.Status != "ok" {
			return false
		}
	}
	return true
}

// Inspect only the locally installed Go toolchain and cached modules. Do not
// allow private-module settings to bypass GOPROXY=off. Do not print raw process
// errors, absolute paths, environment values or private dependency names.
func inspectGo(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := goCommand(ctx, args...)
	cmd.Dir = dir
	cmd.Env = append(cmd.Env, "GOTOOLCHAIN=local", "GOPROXY=off", "GONOPROXY=none", "GOSUMDB=off", "GOVCS=*:off")
	return cmd.Output()
}

type environmentProbe struct {
	lookPath func(string) (string, error)
	goOutput func(context.Context, string, ...string) ([]byte, error)
}

var toolName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.+-]{0,63}$`)

func collectEnvironment(ctx context.Context, profile string, tools []string, p environmentProbe) environmentReport {
	r := environmentReport{Schema: 1, CLI: buildVersion(), OS: runtime.GOOS, Arch: runtime.GOARCH, Profile: profile}
	seen := make(map[string]bool)
	for _, tool := range tools {
		seen[tool] = true
	}
	goRequired := profile == "development" || profile == "build"
	gitRequired := profile == "contribute"
	probeTool := func(name string, required bool) bool {
		_, err := p.lookPath(name)
		if err != nil {
			r.add(name, "missing", required, "not found on PATH; install using your platform's supported method if needed")
			return false
		}
		r.add(name, "ok", required, "found on PATH (not a runtime or service health check)")
		return true
	}
	hasGo := probeTool("go", goRequired || seen["go"])
	probeTool("git", gitRequired || seen["git"])
	delete(seen, "go")
	delete(seen, "git")
	for _, tool := range tools {
		if seen[tool] {
			probeTool(tool, true)
			delete(seen, tool)
		}
	}
	if profile == "serve" {
		if sqliteServiceEnabled {
			r.add("sqlite-service", "ok", true, "CLI was built with CGO; database access is not tested")
		} else {
			r.add("sqlite-service", "missing", true, "install a CGO-enabled service build; the development CLI does not require CGO")
		}
	}
	if !hasGo || profile == "cli" || profile == "serve" || profile == "contribute" {
		return r
	}
	var g struct {
		GOVERSION   string
		GOMOD       string
		CGO_ENABLED string
		CC          string
	}
	raw, err := p.goOutput(ctx, "", "env", "-json", "GOVERSION", "GOMOD", "CGO_ENABLED", "CC")
	if err != nil || json.Unmarshal(raw, &g) != nil || g.GOVERSION == "" {
		r.add("go-toolchain", "unknown", true, "local Go inspection failed; check the project's go/toolchain directive or run go env manually")
		return r
	}
	r.add("go-toolchain", "ok", true, g.GOVERSION)
	if !filepath.IsAbs(g.GOMOD) || filepath.Base(g.GOMOD) != "go.mod" {
		r.add("go-module", "missing", true, "run from an initialized Go module")
		return r
	}
	root := filepath.Dir(g.GOMOD)
	r.add("go-module", "ok", true, "Go module selected with GOWORK=off")
	raw, err = p.goOutput(ctx, root, "list", "-mod=readonly", "-m", "-json", frameworkModule)
	m, moduleErr := decodeProjectModule(raw)
	if err != nil || moduleErr != nil {
		r.add("framework", "unknown", true, "cannot resolve an independent pinned StepHarbor dependency offline; check go.mod and run go mod download if needed")
	} else {
		r.add("framework", "ok", true, m.Version)
		if m.Dir == "" {
			r.add("framework-source", "missing", true, "run stepharbor env setup to download the pinned module")
		} else {
			r.add("framework-source", "ok", true, "module source location resolved")
		}
	}
	if profile != "build" {
		return r
	}
	// Inspect only the currently selected build, not all optional modules in
	// go.mod. A SQLite stub can appear with CGO disabled; its presence alone
	// does not prove that the application executes SQLite operations.
	const format = `{{if .CgoFiles}}cgo {{end}}{{if eq .ImportPath "github.com/mattn/go-sqlite3"}}sqlite{{end}}`
	raw, err = p.goOutput(ctx, root, "list", "-mod=readonly", "-deps", "-f", format, "./...")
	if err != nil {
		r.add("build-dependencies", "unknown", true, "selected package graph could not be loaded offline; resolve dependencies and build errors first")
		return r
	}
	r.add("build-dependencies", "ok", true, "selected package graph loaded; actual compilation and runtime tests are separate")
	cgo, sqlite := false, false
	for _, item := range strings.Fields(string(raw)) {
		cgo = cgo || item == "cgo"
		sqlite = sqlite || item == "sqlite"
	}
	if cgo {
		if _, err := p.lookPath(g.CC); err != nil {
			r.add("c-compiler", "unknown", true, "selected packages use cgo; verify the configured C compiler (including any flags) and compile the project")
		} else {
			r.add("c-compiler", "ok", true, "configured compiler found; compile/link not tested")
		}
	} else {
		r.add("c-compiler", "ok", false, "no active cgo files in the selected package graph")
	}
	if sqlite && g.CGO_ENABLED == "0" {
		r.add("sqlite-driver", "warning", false, "SQLite driver is imported with CGO disabled; actual SQLite operations require a supported build; an import alone does not prove use")
	}
	return r
}

func environment(ctx context.Context, args []string) error {
	action, profile := "show", "cli"
	if args[0] == "doctor" {
		action, profile = "check", "development"
	}
	args = args[1:]
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		if action != "show" {
			return errors.New(environmentUsage)
		}
		action, args = args[0], args[1:]
		profile = "development"
	}
	if action == "setup" {
		if len(args) != 0 {
			return errors.New("env setup takes no arguments; it downloads only the pinned framework module")
		}
		root, err := projectRoot(ctx)
		if err != nil {
			return err
		}
		if _, err := projectModule(ctx); err != nil {
			return err
		}
		cmd := goCommand(ctx, "mod", "download", frameworkModule)
		cmd.Dir, cmd.Stdout, cmd.Stderr = root, os.Stdout, os.Stderr
		return cmd.Run()
	}
	if action != "show" && action != "check" && action != "export" {
		return errors.New(environmentUsage)
	}
	flags := flag.NewFlagSet("env", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&profile, "profile", profile, "environment profile")
	machine := flags.Bool("json", action == "export", "machine-readable output")
	var tools []string
	flags.Func("require", "require an executable on PATH (repeatable)", func(name string) error {
		if !toolName.MatchString(name) || len(tools) >= 32 {
			return errors.New("invalid or excessive executable requirements")
		}
		tools = append(tools, name)
		return nil
	})
	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		fmt.Println(environmentUsage)
		return nil
	} else if err != nil || flags.NArg() != 0 {
		return errors.New(environmentUsage)
	}
	switch profile {
	case "cli", "development", "build", "contribute", "serve":
	default:
		return errors.New("unknown environment profile; see stepharbor env --help")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	r := collectEnvironment(ctx, profile, tools, environmentProbe{exec.LookPath, inspectGo})
	if *machine {
		if err := json.NewEncoder(os.Stdout).Encode(r); err != nil {
			return err
		}
	} else {
		fmt.Printf("StepHarbor %s | %s/%s | %s\n", r.CLI, r.OS, r.Arch, r.Profile)
		for _, check := range r.Checks {
			fmt.Printf("%-20s %-8s %s\n", check.Name, check.Status, check.Detail)
		}
	}
	if action == "check" && !r.ready() {
		return errors.New("required environment checks did not pass")
	}
	return nil
}
