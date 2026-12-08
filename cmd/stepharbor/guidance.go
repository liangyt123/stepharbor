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
		return fmt.Errorf("read framework Skill: %w", err)
	}
	for _, path := range []string{"AGENTS.md", "src/capabilities.json", "plugins/catalog.json"} {
		info, err := os.Lstat(filepath.Join(m.Dir, filepath.FromSlash(path)))
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("framework guidance missing: %s", path)
		}
	}
	target := filepath.Join(root, filepath.FromSlash(skillPath))
	_, err = ensureDirectories(root, ".agents/skills")
	if err != nil {
		return err
	}
	agents := filepath.Join(root, "AGENTS.md")
	if info, err := os.Lstat(agents); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("not a regular file: %s", agents)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if info, err := os.Lstat(target); err == nil {
		if !info.IsDir() {
			return fmt.Errorf("not a directory: %s", target)
		}
		existing, err := regularTree(target)
		if err != nil {
			return err
		}
		if !sameTree(files, existing) {
			return errors.New("existing StepHarbor Skill differs; review and move it aside before reinstalling")
		}
	} else if errors.Is(err, fs.ErrNotExist) {
		// Reserve the destination, so concurrent initialization cannot overwrite it.
		if err := os.Mkdir(target, 0755); err != nil {
			return err
		}
		for name, data := range files {
			path := filepath.Join(target, name)
			if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
				return err
			}
			if err := createFile(path, data); err != nil {
				return err
			}
		}
	} else {
		return err
	}
	if err := ensureAgentNavigation(agents); err != nil {
		return err
	}
	fmt.Printf("Installed StepHarbor guidance for %s\n", m.Version)
	return nil
}

const agentNavigation = `## StepHarbor development

For StepHarbor-related work, use .agents/skills/stepharbor/SKILL.md.
Resolve the pinned framework source directory with:

    GOWORK=off go list -m -f '{{.Dir}}' github.com/liangyt123/stepharbor

Read its AGENTS.md, Skill, capability indexes and relevant source/tests before editing.
Keep the application's own rules and tests in this repository. Do not modify upstream or disclose private code without authorization.
Run gofmt and appropriate tests before committing. Review and contribute reusable capabilities upstream separately.
`

// Preserve the original bytes and permissions. Existing navigation, including
// hand-written instructions, is owned by the application and is never replaced.
// As with Skill sync, run initialization with exclusive project access.
func ensureAgentNavigation(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return createFile(path, []byte("# Application instructions\n\n"+agentNavigation))
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("not a regular file: %s", path)
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return errors.New("AGENTS.md changed during initialization")
	}
	const limit = 4 << 20
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(data) > limit {
		return errors.New("cannot safely read AGENTS.md; add StepHarbor navigation manually")
	}
	if strings.Contains(strings.ReplaceAll(string(data), "\\", "/"), skillPath+"/SKILL.md") {
		fmt.Println("Preserved existing AGENTS.md and StepHarbor navigation")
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
	current, err := os.Lstat(path)
	if err != nil || !current.Mode().IsRegular() || !os.SameFile(opened, current) || current.Size() != int64(len(data)) || !current.ModTime().Equal(info.ModTime()) {
		return errors.New("AGENTS.md changed during initialization")
	}
	if _, err := f.WriteString(prefix + strings.ReplaceAll(agentNavigation, "\n", newline)); err != nil {
		return err
	}
	fmt.Println("Appended StepHarbor navigation to existing AGENTS.md; review the Git diff")
	return nil
}
