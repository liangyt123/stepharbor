package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"
)

// Only explicit stable versions or fixed v0/v1 Go pseudo-versions enter the
// solver. Go still validates the target's canonical version and checksum.
var pseudoTarget = regexp.MustCompile(`^v[01]\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)-(([0-9A-Za-z-]+\.)*0\.)?[0-9]{14}-[a-f0-9]{12}$`)

func validUpdateTarget(version string) bool {
	if stableRelease.MatchString(version) {
		return true
	}
	if !pseudoTarget.MatchString(version) {
		return false
	}
	_, err := time.Parse("20060102150405", version[len(version)-27:len(version)-13])
	return err == nil
}

func floatingUpdateTarget(version string) bool {
	return version == "main" || version == "latest"
}

func validateUpgradeTarget(version string, preview bool) error {
	if validUpdateTarget(version) || preview && floatingUpdateTarget(version) {
		return nil
	}
	if floatingUpdateTarget(version) {
		return fmt.Errorf("apply requires a fixed version; run stepharbor update --preview --to %s and use its apply_command", version)
	}
	return errors.New("upgrade requires an explicit stable release or exact Go pseudo-version; preview also accepts main or latest")
}

type moduleSelection struct {
	Version        string `json:"version"`
	ReplacePath    string `json:"replace_path,omitempty"`
	ReplaceVersion string `json:"replace_version,omitempty"`
}

type selectionChange struct {
	Path   string           `json:"path"`
	Before *moduleSelection `json:"before,omitempty"`
	After  *moduleSelection `json:"after,omitempty"`
}

func selectedModules(ctx context.Context, root, flag string) (map[string]moduleSelection, error) {
	raw, err := candidateGo(ctx, root, "list", flag, "-mod=readonly", "-m", "-json", "all").Output()
	if err != nil {
		return nil, fmt.Errorf("resolve selected module graph: %w", err)
	}
	result := map[string]moduleSelection{}
	dec := json.NewDecoder(bytes.NewReader(raw))
	for {
		var m moduleInfo
		if err := dec.Decode(&m); err == io.EOF {
			return result, nil
		} else if err != nil {
			return nil, err
		}
		if m.Main {
			continue
		}
		selected := moduleSelection{Version: m.Version}
		if m.Replace != nil {
			selected.ReplacePath, selected.ReplaceVersion = m.Replace.Path, m.Replace.Version
		}
		result[m.Path] = selected
	}
}

func moduleChanges(before, after map[string]moduleSelection) []selectionChange {
	paths := make(map[string]bool, len(before)+len(after))
	for p := range before {
		paths[p] = true
	}
	for p := range after {
		paths[p] = true
	}
	changes := make([]selectionChange, 0)
	for p := range paths {
		old, hadOld := before[p]
		next, hasNext := after[p]
		if hadOld && hasNext && old == next {
			continue
		}
		change := selectionChange{Path: p}
		if hadOld {
			change.Before = &old
		}
		if hasNext {
			change.After = &next
		}
		changes = append(changes, change)
	}
	sort.Slice(changes, func(i, j int) bool { return changes[i].Path < changes[j].Path })
	return changes
}

type skillImpact struct {
	State     string   `json:"state"`
	Changed   []string `json:"changed_files,omitempty"`
	Installed string   `json:"installed_state"`
}

func previewSkill(root string, old, next moduleInfo) skillImpact {
	result := skillImpact{State: "unknown", Installed: "unknown"}
	before, e1 := skillTree(old)
	after, e2 := skillTree(next)
	if e1 != nil || e2 != nil {
		return result
	}
	result.State = "unchanged"
	for path, data := range before {
		if other, ok := after[path]; !ok || !bytes.Equal(data, other) {
			result.Changed = append(result.Changed, filepath.ToSlash(path))
		}
	}
	for path := range after {
		if _, ok := before[path]; !ok {
			result.Changed = append(result.Changed, filepath.ToSlash(path))
		}
	}
	sort.Strings(result.Changed)
	if len(result.Changed) != 0 {
		result.State = "changed"
	}
	expected, err := skillExpected(root)
	if err != nil {
		return result
	}
	if !expected {
		result.Installed = "not_installed"
		return result
	}
	target, err := skillTarget(root)
	if err != nil {
		result.Installed = "missing_or_invalid"
		return result
	}
	local, err := regularTree(target)
	if err != nil {
		result.Installed = "missing_or_invalid"
	} else if sameTree(local, after) {
		result.Installed = "matches_target"
	} else if sameTree(local, before) {
		result.Installed = "sync_required"
	} else {
		result.Installed = "local_changes_review_required"
	}
	return result
}

func buildUpgradePreview(ctx context.Context, root, flag string, old, next moduleInfo, before map[string]moduleSelection, snapshot moduleSnapshot, candidate []string) (map[string]any, error) {
	after, err := selectedModules(ctx, root, flag)
	if err != nil {
		return nil, err
	}
	files := make([]string, 0, len(moduleFiles))
	for i, path := range candidate {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		if !bytes.Equal(snapshot.data[i], data) {
			files = append(files, moduleFiles[i])
		}
	}
	return map[string]any{
		"schema": 2, "cli": buildVersion(), "framework": old.Version, "target": next.Version,
		"target_verified": true, "module_files_changed": files, "dependency_changes": moduleChanges(before, after),
		"skill": previewSkill(root, old, next), "api_compatibility": "not_checked", "persistence_compatibility": "not_checked",
		"cli_install": "go install " + frameworkModule + "/cmd/stepharbor@" + next.Version,
		"note":        "Go selected the exact target and mod verify succeeded. Preview uses temporary module files and may download dependencies to the Go cache. No business files, CLI or Skill installed. Compatibility and business tests still required; apply resolves again.",
	}, nil
}

func writeUpgradePreview(report map[string]any) error {
	return json.NewEncoder(os.Stdout).Encode(report)
}
