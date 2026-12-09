package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const qualityUsage = `Usage: stepharbor check [--staged | --race | --skill]
       stepharbor hooks install|status|uninstall
       stepharbor ci init --ref FULL_COMMIT_SHA [--cgo] [--race]
       stepharbor ci run [--race]
check validates the current Go module and installed guidance; --skill checks only the pinned Skill offline; --staged checks only added or changed Go files in the Git index. No automatic formatting or staging.`
const consumerHook = "#!/bin/sh\n# StepHarbor consumer hook\nexec stepharbor check --staged\n"

func gitOutput(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	return cmd.Output()
}

func gitRoot(ctx context.Context) (string, error) {
	raw, err := gitOutput(ctx, "", "rev-parse", "--show-toplevel")
	if err != nil {
		return "", errors.New("run from a Git worktree")
	}
	return strings.TrimSpace(string(raw)), nil
}

func formatterPath(ctx context.Context, dir string) (string, error) {
	cmd := goCommand(ctx, "env", "GOROOT")
	cmd.Dir = dir
	raw, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("resolve Go formatter: %w", err)
	}
	name := "gofmt"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(strings.TrimSpace(string(raw)), "bin", name), nil
}

func checkFormat(ctx context.Context, formatter, name string, raw []byte) error {
	cmd := exec.CommandContext(ctx, formatter)
	cmd.Stdin = bytes.NewReader(raw)
	cmd.Stderr = os.Stderr
	formatted, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("cannot format %q: %w", name, err)
	}
	if !bytes.Equal(raw, formatted) {
		return fmt.Errorf("unformatted Go file %q; run gofmt -w and stage intended changes", name)
	}
	return nil
}

func stagedFormat(ctx context.Context, root, formatter string) error {
	raw, err := gitOutput(ctx, root, "diff", "--cached", "--name-only", "--diff-filter=ACMR", "--no-renames", "-z")
	if err != nil {
		return err
	}
	for _, name := range strings.Split(string(raw), "\x00") {
		if !strings.HasSuffix(name, ".go") {
			continue
		}
		data, err := gitOutput(ctx, root, "show", ":"+name)
		if err != nil {
			return fmt.Errorf("read staged file %q: %w", name, err)
		}
		if err := checkFormat(ctx, formatter, name, data); err != nil {
			return err
		}
	}
	return nil
}

func moduleFormat(ctx context.Context, root, formatter string) error {
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root {
				if strings.HasPrefix(d.Name(), ".") || strings.HasPrefix(d.Name(), "_") || d.Name() == "vendor" {
					return filepath.SkipDir
				}
				if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
					return filepath.SkipDir
				} else if !errors.Is(err, fs.ErrNotExist) {
					return err
				}
			}
			return nil
		}
		if !d.Type().IsRegular() || !strings.HasSuffix(d.Name(), ".go") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return checkFormat(ctx, formatter, path, raw)
	})
}

func quality(ctx context.Context, args []string) error {
	if args[0] == "ci" {
		return consumerCI(ctx, args[1:])
	}
	if args[0] == "hooks" {
		if len(args) == 2 && args[1] != "--help" && args[1] != "help" {
			return manageHook(ctx, args[1])
		}
		if len(args) == 2 {
			fmt.Println(qualityUsage)
			return nil
		}
		return errors.New(qualityUsage)
	}
	flags := flag.NewFlagSet("check", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	staged := flags.Bool("staged", false, "check Git index")
	race := flags.Bool("race", false, "run race-enabled tests")
	skill := flags.Bool("skill", false, "require exact pinned Skill; offline only")
	if err := flags.Parse(args[1:]); errors.Is(err, flag.ErrHelp) {
		fmt.Println(qualityUsage)
		return nil
	} else if err != nil || flags.NArg() != 0 || (*staged && (*race || *skill) || *race && *skill) {
		return errors.New(qualityUsage)
	}
	if *staged {
		root, err := gitRoot(ctx)
		if err != nil {
			return err
		}
		formatter, err := formatterPath(ctx, root)
		if err != nil {
			return err
		}
		return stagedFormat(ctx, root, formatter)
	}
	if *skill {
		raw, err := inspectGo(ctx, "", "env", "GOMOD")
		if err != nil {
			return errors.New("cannot resolve project module offline")
		}
		path := strings.TrimSpace(string(raw))
		if !filepath.IsAbs(path) || filepath.Base(path) != "go.mod" {
			return errors.New("run from an independent Go module")
		}
		return checkPinnedSkill(ctx, filepath.Dir(path))
	}
	root, err := projectRoot(ctx)
	if err != nil {
		return err
	}
	expected, err := skillExpected(root)
	if err != nil {
		return err
	}
	if expected {
		if err := checkPinnedSkill(ctx, root); err != nil {
			return err
		}
	}
	formatter, err := formatterPath(ctx, root)
	if err != nil {
		return err
	}
	if err := moduleFormat(ctx, root, formatter); err != nil {
		return err
	}
	test := []string{"test", "-mod=readonly", "-count=1", "-timeout=3m"}
	if *race {
		test = append(test, "-race")
	}
	for _, argv := range [][]string{{"mod", "verify"}, {"vet", "-mod=readonly", "./..."}, append(test, "./...")} {
		cmd := goCommand(ctx, argv...)
		cmd.Dir, cmd.Stdout, cmd.Stderr = root, os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("go %s: %w", argv[0], err)
		}
	}
	return nil
}

// Preserve every pre-existing custom hook path and hook. Git worktrees may
// share the default hooks directory; use the path reported by Git itself.
func manageHook(ctx context.Context, action string) error {
	if action != "install" && action != "status" && action != "uninstall" {
		return errors.New(qualityUsage)
	}
	root, err := gitRoot(ctx)
	if err != nil {
		return err
	}
	if _, err := gitOutput(ctx, root, "config", "--get", "core.hooksPath"); err == nil {
		return errors.New("existing core.hooksPath; integrate stepharbor check --staged into your hook manually")
	} else {
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 {
			return err
		}
	}
	raw, err := gitOutput(ctx, root, "rev-parse", "--git-path", "hooks/pre-commit")
	if err != nil {
		return err
	}
	path := strings.TrimSpace(string(raw))
	if path == "" {
		return errors.New("Git returned an empty hook path")
	}
	// Git reports relative paths from the command directory, not the caller.
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	return manageHookFile(path, action)
}

func manageHookFile(path, action string) error {
	if !filepath.IsAbs(path) {
		return errors.New("Git hook path is not absolute")
	}
	dir := filepath.Dir(path)
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return errors.New("default Git hooks directory must exist and be a real directory")
	}
	info, err = os.Lstat(path)
	if err == nil {
		if !info.Mode().IsRegular() || info.Size() != int64(len(consumerHook)) {
			return errors.New("existing pre-commit hook is not managed by StepHarbor")
		}
		data, err := os.ReadFile(path)
		if err != nil || string(data) != consumerHook {
			return errors.New("existing pre-commit hook is not managed by StepHarbor")
		}
		if action == "uninstall" {
			return os.Remove(path)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm()&0111 == 0 {
			return errors.New("StepHarbor hook exists but is not executable; review its permissions")
		}
		fmt.Println("StepHarbor pre-commit hook installed")
		return nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if action != "install" {
		fmt.Println("StepHarbor pre-commit hook not installed")
		return nil
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0755)
	if err != nil {
		return err
	}
	_, err = io.WriteString(f, consumerHook)
	return errors.Join(err, f.Close())
}
