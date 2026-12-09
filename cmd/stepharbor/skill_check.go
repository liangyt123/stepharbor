package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// A library-only consumer need not install agent guidance. Once navigation or
// the Skill directory exists, ordinary quality checks also validate guidance.
func skillExpected(root string) (bool, error) {
	for _, rel := range []string{".agents", ".agents/skills", skillPath} {
		info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(rel)))
		if errors.Is(err, os.ErrNotExist) {
			break
		}
		if err != nil {
			return false, err
		}
		if !info.IsDir() || rel == skillPath {
			return true, nil
		}
	}
	path := filepath.Join(root, "AGENTS.md")
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() || info.Size() > 4<<20 {
		return false, errors.New("cannot safely inspect AGENTS.md")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	return strings.Contains(strings.ReplaceAll(string(raw), "\\", "/"), skillPath+"/SKILL.md"), nil
}

func verifyInstalledSkill(root string, m moduleInfo) error {
	want, err := skillTree(m)
	if err != nil {
		return fmt.Errorf("pinned Skill unavailable for %s; run env setup: %w", m.Version, err)
	}
	target, err := skillTarget(root)
	if err != nil {
		return err
	}
	got, err := regularTree(target)
	if err != nil {
		return fmt.Errorf("invalid installed Skill: %w", err)
	}
	if !sameTree(want, got) {
		return fmt.Errorf("installed Skill differs from pinned framework %s (missing, extra or changed files); review changes and use sync --from PREVIOUS_VERSION; no files modified", m.Version)
	}
	return nil
}

func checkPinnedSkill(ctx context.Context, root string) error {
	raw, err := inspectGo(ctx, root, "list", "-mod=readonly", "-m", "-json", frameworkModule)
	if err != nil {
		return errors.New("cannot resolve pinned framework offline; run env setup")
	}
	m, err := decodeProjectModule(raw)
	if err != nil {
		return err
	}
	if err := verifyInstalledSkill(root, m); err != nil {
		return err
	}
	fmt.Printf("Skill matches pinned framework %s\n", m.Version)
	return nil
}
