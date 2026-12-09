package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

var moduleFiles = []string{"go.mod", "go.sum"}

type moduleSnapshot struct {
	data [2][]byte
	mode [2]os.FileMode
}

func moduleGit(ctx context.Context, root string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = root
	return cmd.Output()
}

// Compare exact committed bytes as well as the index/worktree status. The
// caller must keep exclusive access to the module throughout the operation.
func cleanModuleSnapshot(ctx context.Context, root string) (moduleSnapshot, string, error) {
	var before moduleSnapshot
	prefix, err := moduleGit(ctx, root, "rev-parse", "--show-prefix")
	if err != nil {
		return before, "", err
	}
	p := strings.TrimSuffix(string(prefix), "\n")
	status, err := moduleGit(ctx, root, "status", "--porcelain", "--untracked-files=all", "--", "go.mod", "go.sum")
	if err != nil || len(status) != 0 {
		return before, "", errors.New("commit or review pending go.mod/go.sum changes before updating")
	}
	for i, name := range moduleFiles {
		path := filepath.Join(root, name)
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() {
			return before, "", fmt.Errorf("%s must be a regular committed file", name)
		}
		before.mode[i] = info.Mode().Perm()
		before.data[i], err = os.ReadFile(path)
		if err != nil {
			return before, "", err
		}
		committed, err := moduleGit(ctx, root, "show", "HEAD:"+p+name)
		if err != nil || !bytes.Equal(committed, before.data[i]) {
			return before, "", fmt.Errorf("%s differs from the committed bytes", name)
		}
	}
	return before, p, nil
}

func candidateGo(ctx context.Context, root string, args ...string) *exec.Cmd {
	cmd := goCommand(ctx, args...)
	cmd.Dir = root
	cmd.Env = append(cmd.Env, "GOFLAGS=")
	return cmd
}

// Resolve with Go's own module solver in an alternate modfile; never run
// business tests or change the installed CLI, Skill, workflows, or data.
func changeModule(ctx context.Context, root, version, rollback string, preview bool) error {
	requested := version
	if rollback == "" {
		if err := validateUpgradeTarget(version, preview); err != nil {
			return err
		}
	}
	before, prefix, err := cleanModuleSnapshot(ctx, root)
	if err != nil {
		return err
	}
	staging, err := os.MkdirTemp(root, ".stepharbor-update-")
	if err != nil {
		return err
	}
	preserve := false
	defer func() {
		if !preserve {
			_ = os.RemoveAll(staging)
		}
	}()
	candidate := []string{filepath.Join(staging, "candidate.mod"), filepath.Join(staging, "candidate.sum")}
	var desired [2][]byte
	if rollback != "" {
		if _, err := moduleGit(ctx, root, "rev-parse", "--verify", rollback+"^{commit}"); err != nil {
			return errors.New("rollback requires a locally available reviewed commit")
		}
		for i, name := range moduleFiles {
			desired[i], err = moduleGit(ctx, root, "show", rollback+":"+prefix+name)
			if err != nil {
				return fmt.Errorf("read rollback %s: %w", name, err)
			}
		}
	} else {
		desired = before.data
	}
	for i, path := range candidate {
		if err := os.WriteFile(path, desired[i], before.mode[i]); err != nil {
			return err
		}
	}
	flag := "-modfile=" + candidate[0]
	var previous moduleInfo
	var oldGraph map[string]moduleSelection
	if rollback == "" {
		raw, err := candidateGo(ctx, root, "list", flag, "-mod=readonly", "-m", "-json", frameworkModule).Output()
		if err != nil {
			return fmt.Errorf("resolve existing module: %w", err)
		}
		previous, err = decodeProjectModule(raw)
		if err != nil {
			return err
		}
		if preview {
			oldGraph, err = selectedModules(ctx, root, flag)
			if err != nil {
				return err
			}
		}
		if floatingUpdateTarget(version) {
			raw, err := candidateGo(ctx, root, "list", flag, "-mod=readonly", "-m", "-json", frameworkModule+"@"+version).Output()
			if err != nil {
				return fmt.Errorf("resolve upgrade reference %s: %w", version, err)
			}
			resolved, err := decodeProjectModule(raw)
			if err != nil || !validUpdateTarget(resolved.Version) {
				return errors.New("reference did not resolve to a supported fixed stable release or Go pseudo-version")
			}
			version = resolved.Version
		}
		cmd := candidateGo(ctx, root, "get", flag, frameworkModule+"@"+version)
		cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("resolve candidate module: %w", err)
		}
	}
	raw, err := candidateGo(ctx, root, "list", flag, "-mod=readonly", "-m", "-json", frameworkModule).Output()
	if err != nil {
		return fmt.Errorf("validate candidate module: %w", err)
	}
	m, err := decodeProjectModule(raw)
	if err != nil || rollback == "" && m.Version != version {
		return errors.New("candidate must select the requested independent framework module without replace")
	}
	cmd := candidateGo(ctx, root, "mod", "verify", flag)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("verify candidate module: %w", err)
	}
	if preview {
		report, err := buildUpgradePreview(ctx, root, flag, previous, m, oldGraph, before, candidate)
		if err != nil {
			return err
		}
		latest, _, err := cleanModuleSnapshot(ctx, root)
		if err != nil || !bytes.Equal(latest.data[0], before.data[0]) || !bytes.Equal(latest.data[1], before.data[1]) || latest.mode != before.mode {
			return errors.New("module files changed while preparing preview")
		}
		report["requested_target"] = requested
		report["apply_command"] = "stepharbor update --apply --to " + m.Version
		return writeUpgradePreview(report)
	}
	for i, path := range candidate {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if rollback != "" && !bytes.Equal(desired[i], data) {
			return errors.New("rollback verification changed the requested historical module bytes; no files replaced")
		}
		if err := os.Chmod(path, before.mode[i]); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(staging, moduleFiles[i]+".backup"), before.data[i], before.mode[i]); err != nil {
			return err
		}
	}
	latest, _, err := cleanModuleSnapshot(ctx, root)
	if err != nil || !bytes.Equal(latest.data[0], before.data[0]) || !bytes.Equal(latest.data[1], before.data[1]) || latest.mode != before.mode {
		return errors.New("module files changed while preparing candidate; no files replaced")
	}
	// A two-file rename is not a transaction. Keep originals on disk until
	// both replacements succeed; report their location before the first move.
	fmt.Fprintln(os.Stderr, "Module recovery files:", staging)
	if err := os.Rename(candidate[0], filepath.Join(root, moduleFiles[0])); err != nil {
		return err
	}
	if err := os.Rename(candidate[1], filepath.Join(root, moduleFiles[1])); err != nil {
		if restore := os.Rename(filepath.Join(staging, "go.mod.backup"), filepath.Join(root, "go.mod")); restore != nil {
			preserve = true
			return errors.Join(err, fmt.Errorf("restore go.mod from %s: %w", staging, restore))
		}
		return err
	}
	fmt.Printf("Selected framework %s. Review go.mod/go.sum, run stepharbor check, then commit; synchronize Skill separately.\n", m.Version)
	return nil
}

func moduleUpdate(ctx context.Context, args []string) error {
	if len(args) != 3 {
		return errors.New(updateUsage)
	}
	version, rollback := "", ""
	switch args[0] {
	case "--apply", "--preview":
		if args[1] != "--to" {
			return errors.New(updateUsage)
		}
		if err := validateUpgradeTarget(args[2], args[0] == "--preview"); err != nil {
			return err
		}
		version = args[2]
	case "--rollback":
		if args[1] != "--ref" || !commitSHA.MatchString(args[2]) {
			return errors.New(updateUsage)
		}
		rollback = args[2]
	default:
		return errors.New(updateUsage)
	}
	root, err := projectRoot(ctx)
	if err != nil {
		return err
	}
	if rollback != "" {
		if _, err := projectModule(ctx); err != nil {
			return err
		}
	}
	return changeModule(ctx, root, version, rollback, args[0] == "--preview")
}
