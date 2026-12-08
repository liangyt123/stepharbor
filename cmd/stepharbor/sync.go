package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const syncUsage = "Usage: stepharbor sync --from VERSION [--apply]\nPreview by default. Both exact module versions must already be cached. Only the unmodified installed StepHarbor Skill is replaced."

var syncVersion = regexp.MustCompile(`^v[01]\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z.-]+)?$`)

func cachedSkillModule(ctx context.Context, version string) (moduleInfo, error) {
	if !syncVersion.MatchString(version) {
		return moduleInfo{}, errors.New("--from must be the exact previous Go module version")
	}
	raw, err := inspectGo(ctx, "", "list", "-mod=readonly", "-m", "-json", frameworkModule+"@"+version)
	if err != nil {
		return moduleInfo{}, errors.New("previous module not available offline; download its exact version first")
	}
	m, err := decodeProjectModule(raw)
	if err != nil || m.Version != version || m.Dir == "" {
		return moduleInfo{}, errors.New("previous module source not cached; download its exact version first")
	}
	return m, nil
}

func skillTree(m moduleInfo) (map[string][]byte, error) {
	if m.Dir == "" {
		return nil, errors.New("module source not cached")
	}
	files, err := regularTree(filepath.Join(m.Dir, filepath.FromSlash(skillPath)))
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"SKILL.md", filepath.Join("references", "development.md")} {
		if len(files[name]) == 0 {
			return nil, fmt.Errorf("incomplete framework Skill: %s", name)
		}
	}
	return files, nil
}

func skillTarget(root string) (string, error) {
	path := root
	for _, part := range []string{".agents", "skills", "stepharbor"} {
		path = filepath.Join(path, part)
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() {
			return "", errors.New("installed Skill directory is missing or not a regular directory; inspect it or run init")
		}
	}
	return path, nil
}

// Sync replaces only a complete, unchanged upstream Skill. Stage the new tree
// beside the existing one; preserve the backup if restoration fails. Run with
// exclusive project access, not concurrently with an editor or other sync.
func syncSkill(root string, previous, current moduleInfo, apply bool) error {
	target, err := skillTarget(root)
	if err != nil {
		return err
	}
	before, err := skillTree(previous)
	if err != nil {
		return err
	}
	after, err := skillTree(current)
	if err != nil {
		return err
	}
	local, err := regularTree(target)
	if err != nil {
		return err
	}
	if sameTree(local, after) {
		fmt.Println("Skill already matches", current.Version)
		return nil
	}
	if !sameTree(local, before) {
		return errors.New("installed Skill differs from the exact previous version; review local changes manually, no files replaced")
	}
	fmt.Printf("Skill %s -> %s (%d files -> %d files)\n", previous.Version, current.Version, len(before), len(after))
	if !apply {
		fmt.Println("Preview only; repeat with --apply after review")
		return nil
	}
	parent := filepath.Dir(target)
	staging, err := os.MkdirTemp(parent, ".stepharbor-sync-")
	if err != nil {
		return err
	}
	preserve := false
	defer func() {
		if !preserve {
			_ = os.RemoveAll(staging)
		}
	}()
	next, backup := filepath.Join(staging, "new"), filepath.Join(staging, "previous")
	if err := os.Mkdir(next, 0755); err != nil {
		return err
	}
	for name, data := range after {
		path := filepath.Join(next, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return err
		}
		if err := createFile(path, data); err != nil {
			return err
		}
	}
	// Recheck the complete source tree immediately before moving it aside.
	if _, err := skillTarget(root); err != nil {
		return err
	}
	local, err = regularTree(target)
	if err != nil || !sameTree(local, before) {
		return errors.New("installed Skill changed during sync; no files replaced")
	}
	if err := os.Rename(target, backup); err != nil {
		return err
	}
	if err := os.Rename(next, target); err != nil {
		if restoreErr := os.Rename(backup, target); restoreErr != nil {
			preserve = true
			return errors.Join(err, fmt.Errorf("restore previous Skill from %s: %w", backup, restoreErr))
		}
		return err
	}
	fmt.Println("Skill synchronized; review the Git diff before committing")
	return nil
}

func syncCommand(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("sync", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	from := flags.String("from", "", "exact previous module version")
	apply := flags.Bool("apply", false, "replace only an unchanged Skill")
	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		fmt.Println(syncUsage)
		return nil
	} else if err != nil || flags.NArg() != 0 || !syncVersion.MatchString(*from) {
		return errors.New(syncUsage)
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	raw, err := inspectGo(ctx, "", "env", "GOMOD")
	if err != nil {
		return errors.New("cannot resolve project module offline")
	}
	// Use the same offline module resolution as catalog discovery.
	current, err := inspectGo(ctx, "", "list", "-mod=readonly", "-m", "-json", frameworkModule)
	if err != nil {
		return errors.New("cannot resolve pinned framework offline; run doctor and env setup")
	}
	m, err := decodeProjectModule(current)
	if err != nil {
		return err
	}
	// Resolve go.mod without triggering network or switching workspaces.
	root := filepath.Dir(strings.TrimSpace(string(raw)))
	if !filepath.IsAbs(root) || filepath.Base(strings.TrimSpace(string(raw))) != "go.mod" {
		return errors.New("run from an independent Go module")
	}
	old, err := cachedSkillModule(ctx, *from)
	if err != nil {
		return err
	}
	return syncSkill(root, old, m, *apply)
}
