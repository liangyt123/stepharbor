package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Use the worktree's Git metadata directory, never a tracked business path.
func contributionDirectory(ctx context.Context, create bool) (string, error) {
	raw, err := gitOutput(ctx, "", "rev-parse", "--absolute-git-dir")
	if err != nil {
		return "", err
	}
	root := strings.TrimSpace(string(raw))
	if !filepath.IsAbs(root) {
		return "", errors.New("Git metadata path must be absolute")
	}
	if create {
		return ensureDirectories(root, "stepharbor/contributions")
	}
	for _, part := range []string{"stepharbor", "contributions"} {
		root = filepath.Join(root, part)
		info, err := os.Lstat(root)
		if err != nil {
			return "", err
		}
		if !info.IsDir() {
			return "", errors.New("local contribution directory is not a real directory")
		}
	}
	return root, nil
}

func prepareContribution(ctx context.Context, in io.Reader, out io.Writer) error {
	p, err := decodeProposal(in)
	if err != nil {
		return err
	}
	m, err := projectModule(ctx)
	if err != nil {
		return err
	}
	if p.FrameworkVersion != "" && p.FrameworkVersion != m.Version {
		return errors.New("proposal version differs from pinned dependency; verify against the current pin or use an explicit proposal file")
	}
	p.FrameworkVersion = m.Version
	if p.Schema == 0 {
		p.Schema = 1
	}
	if err := p.validate(); err != nil {
		return err
	}
	dir, err := contributionDirectory(ctx, true)
	if err != nil {
		return err
	}
	id := p.digest()
	path := filepath.Join(dir, "proposal-"+id+".json")
	raw, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	if len(raw)+1 > contributionLimit {
		return errors.New("normalized proposal exceeds size limit")
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		prior, err := loadProposal(path)
		if err != nil || prior != p {
			return errors.New("existing proposal differs from its content ID; preserve and inspect it")
		}
		return json.NewEncoder(out).Encode(map[string]string{"id": id, "path": path, "framework_version": m.Version})
	}
	if err != nil {
		return err
	}
	_, err = f.Write(append(raw, '\n'))
	if err := errors.Join(err, f.Close()); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return json.NewEncoder(out).Encode(map[string]string{"id": id, "path": path, "framework_version": m.Version})
}

func localContributions(ctx context.Context) ([]string, error) {
	paths := []string{}
	dir, err := contributionDirectory(ctx, false)
	if errors.Is(err, os.ErrNotExist) {
		return paths, nil
	}
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		id := strings.TrimSuffix(strings.TrimPrefix(e.Name(), "proposal-"), ".json")
		if e.Type().IsRegular() && e.Name() == "proposal-"+id+".json" && reviewSHA.MatchString(id) {
			paths = append(paths, filepath.Join(dir, e.Name()))
		}
	}
	return paths, nil
}

func listContributions(ctx context.Context, out io.Writer) error {
	paths, err := localContributions(ctx)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(paths)
}

// The existing hook stays unchanged. This advisory check never loads proposals,
// calls a model or contacts GitHub, and never blocks a successful format check.
func remindContributions(ctx context.Context, out io.Writer) {
	if paths, err := localContributions(ctx); err == nil && len(paths) > 0 {
		fmt.Fprintln(out, "StepHarbor: local contributions exist; run stepharbor contribute list and review their migration status.")
	}
}
