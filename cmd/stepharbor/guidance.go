package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const skillPath = ".agents/skills/stepharbor"

// Read only regular files, and reject symlinked or special entries rather than
// copying files outside the downloaded source or the application's directory.
func regularTree(root string) (map[string][]byte, error) {
	files := make(map[string][]byte)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("not a regular file: %s", path)
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[rel] = data
		return nil
	})
	return files, err
}

func sameTree(a, b map[string][]byte) bool {
	if len(a) != len(b) {
		return false
	}
	for name, data := range a {
		other, ok := b[name]
		if !ok || !bytes.Equal(data, other) {
			return false
		}
	}
	return true
}

// Walk directory components without following an existing symbolic link.
func ensureDirectories(root, relative string) (string, error) {
	path := root
	for _, part := range strings.Split(filepath.FromSlash(relative), string(filepath.Separator)) {
		path = filepath.Join(path, part)
		if err := os.Mkdir(path, 0755); err != nil && !errors.Is(err, fs.ErrExist) {
			return "", err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return "", err
		}
		if !info.IsDir() {
			return "", fmt.Errorf("not a directory: %s", path)
		}
	}
	return path, nil
}

func createFile(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return errors.Join(err, f.Close())
}

func installGuidance(root string, m moduleInfo) error {
	files, err := skillTree(m)
	if err != nil {
		return guidanceFailure("SKILL_SOURCE_INVALID", "preflight", skillPath, "Framework Skill is unavailable or incomplete", "Run env setup and verify the pinned module", true, err)
	}
	for _, path := range []string{"AGENTS.md", "src/capabilities.json", "plugins/catalog.json"} {
		info, err := os.Lstat(filepath.Join(m.Dir, filepath.FromSlash(path)))
		if err != nil || !info.Mode().IsRegular() {
			return guidanceFailure("SKILL_SOURCE_INVALID", "preflight", skillPath, "Framework guidance is incomplete", "Run env setup and verify the pinned module", true, err)
		}
	}
	agents := filepath.Join(root, "AGENTS.md")
	if err := agentNavigationChange(agents, false); err != nil {
		return err
	}
	// Check existing destination components without creating directories.
	target := root
	for _, part := range []string{".agents", "skills", "stepharbor"} {
		target = filepath.Join(target, part)
		info, err := os.Lstat(target)
		if errors.Is(err, fs.ErrNotExist) {
			break
		}
		if err != nil || !info.IsDir() {
			return guidanceFailure("SKILL_CONFLICT", "preflight", skillPath, "Skill destination is not a regular directory", "Inspect the existing directory; never replace team files", true, err)
		}
	}
	target = filepath.Join(root, filepath.FromSlash(skillPath))
	if _, err := os.Lstat(target); err == nil {
		existing, err := regularTree(target)
		if err != nil || !sameTree(files, existing) {
			return guidanceFailure("SKILL_CONFLICT", "preflight", skillPath, "Existing StepHarbor Skill differs", "Review local changes or use sync with the exact previous version", true, err)
		}
	} else if errors.Is(err, fs.ErrNotExist) {
		if err := installNewSkill(root, target, files); err != nil {
			return guidanceFailure("SKILL_INSTALL_FAILED", "apply", skillPath, "Skill installation did not complete", "Inspect destination directories and retry after correcting the problem", true, err)
		}
	} else {
		return guidanceFailure("SKILL_CONFLICT", "preflight", skillPath, "Cannot inspect Skill destination", "Inspect the existing directory", true, err)
	}
	if err := ensureAgentNavigation(agents); err != nil {
		return afterSkill(err)
	}
	return nil
}

// Stage the complete tree before exposing it. Exclusive project access is
// required, as in sync. On failure only newly created parent directories may
// remain; never remove an existing target or business file.
func installNewSkill(root, target string, files map[string][]byte) error {
	parent, err := ensureDirectories(root, ".agents/skills")
	if err != nil {
		return err
	}
	staging, err := os.MkdirTemp(parent, ".stepharbor-init-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	for name, data := range files {
		path := filepath.Join(staging, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return err
		}
		if err := createFile(path, data); err != nil {
			return err
		}
	}
	if _, err := os.Lstat(target); !errors.Is(err, fs.ErrNotExist) {
		return errors.New("Skill destination appeared during initialization")
	}
	return os.Rename(staging, target)
}

const agentNavigation = `## StepHarbor development

For StepHarbor-related work, use .agents/skills/stepharbor/SKILL.md.
For routine application development, follow its consumer fast path: resolve the pinned module, read the relevant public guide, and validate the caller. Load framework maintenance rules and internal source only when the task scope or concrete risk requires them.
Keep the application's own rules and tests in this repository. Do not modify upstream or disclose private code without authorization.
Run gofmt and appropriate tests before committing. Review and contribute reusable capabilities upstream separately.
`

// Preserve the original bytes and permissions. Existing navigation, including
// hand-written instructions, is owned by the application and is never replaced.
// As with Skill sync, run initialization with exclusive project access.
func ensureAgentNavigation(path string) error {
	return agentNavigationChange(path, true)
}

func agentNavigationChange(path string, apply bool) error {
	phase := "preflight"
	if apply {
		phase = "apply"
	}
	fail := func(code, message string, cause error) error {
		return agentsFailure(code, phase, message, cause)
	}
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		if !apply {
			return nil
		}
		if err := createFile(path, []byte("# Application instructions\n\n"+agentNavigation)); err != nil {
			return fail("AGENTS_WRITE_FAILED", "Could not create AGENTS.md; inspect for a partial file", err)
		}
		return nil
	}
	if err != nil {
		return fail("AGENTS_READ_FAILED", "Cannot inspect AGENTS.md", err)
	}
	if !info.Mode().IsRegular() {
		return fail("AGENTS_INVALID_FILE", "AGENTS.md must be a regular file", nil)
	}
	f, err := os.Open(path)
	if err != nil {
		return fail("AGENTS_READ_FAILED", "Cannot open AGENTS.md", err)
	}
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		_ = f.Close()
		return fail("AGENTS_CONCURRENT_CHANGE", "AGENTS.md changed during initialization", err)
	}
	const limit = 4 << 20
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err = errors.Join(err, f.Close()); err != nil || len(data) > limit {
		return fail("AGENTS_READ_FAILED", "Cannot safely read AGENTS.md; limit is 4 MiB", err)
	}
	if strings.Contains(strings.ReplaceAll(string(data), "\\", "/"), skillPath+"/SKILL.md") {
		return nil
	}
	f, err = os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return fail("AGENTS_WRITE_FAILED", "Cannot append navigation to AGENTS.md", err)
	}
	current, err := f.Stat()
	if err != nil || !current.Mode().IsRegular() || !os.SameFile(opened, current) || current.Size() != int64(len(data)) || !current.ModTime().Equal(info.ModTime()) {
		_ = f.Close()
		return fail("AGENTS_CONCURRENT_CHANGE", "AGENTS.md changed during initialization", err)
	}
	if !apply {
		if err := f.Close(); err != nil {
			return fail("AGENTS_WRITE_FAILED", "Cannot verify append access", err)
		}
		return nil
	}
	newline := "\n"
	if bytes.Contains(data, []byte("\r\n")) {
		newline = "\r\n"
	}
	prefix := ""
	if len(data) != 0 {
		prefix = newline
		if !bytes.HasSuffix(data, []byte("\n")) {
			prefix += newline
		}
	}
	_, err = f.WriteString(prefix + strings.ReplaceAll(agentNavigation, "\n", newline))
	if err = errors.Join(err, f.Close()); err != nil {
		return fail("AGENTS_WRITE_FAILED", "Navigation write failed; inspect the Git diff for a partial append before retrying", err)
	}
	return nil
}
