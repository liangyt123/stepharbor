package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Only repository-local, explicit grants count. This is a CLI policy, not a
// sandbox against other processes with the same Git credentials.
func contributionConfig(ctx context.Context, key string) ([]string, error) {
	raw, err := gitOutput(ctx, "", "config", "--local", "--no-includes", "--null", "--get-all", key)
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 {
			return nil, nil
		}
		return nil, errors.New("cannot read repository-local contribution policy")
	}
	if len(raw) > 32<<10 || len(raw) == 0 || raw[len(raw)-1] != 0 {
		return nil, errors.New("invalid contribution policy")
	}
	values := strings.Split(string(raw[:len(raw)-1]), "\x00")
	for _, value := range values {
		if strings.TrimSpace(value) == "" || !utf8.ValidString(value) {
			return nil, errors.New("empty or invalid contribution policy value")
		}
	}
	return values, nil
}

func authorizeContribution(ctx context.Context, p proposal) error {
	kinds, err := contributionConfig(ctx, "stepharbor.contributionAllow")
	if err != nil {
		return err
	}
	allowed := false
	for _, kind := range kinds {
		switch kind {
		case "bug", "capability", "rule", "documentation":
		default:
			return errors.New("invalid contribution kind in repository-local policy")
		}
		allowed = allowed || kind == p.Kind
	}
	if !allowed {
		return errors.New("public contribution disabled for this kind; repository owner must explicitly grant it")
	}
	return checkContributionText(ctx, p.Title+"\n"+p.body())
}

var privateMarkers = []*regexp.Regexp{
	regexp.MustCompile(`-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY-----`),
	regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{30,}|AKIA[A-Z0-9]{16})\b`),
	regexp.MustCompile(`(?i)https?://[^\s/@]+:[^\s/@]+@`),
}

func checkContributionText(ctx context.Context, content string) error {
	if !utf8.ValidString(content) || strings.ContainsRune(content, 0) {
		return errors.New("non-text contribution requires manual review; not accepted by this check")
	}
	for _, pattern := range privateMarkers {
		if pattern.MatchString(content) {
			return errors.New("contribution contains a possible credential; inspect locally and sanitize before publication")
		}
	}
	deny, err := contributionConfig(ctx, "stepharbor.contributionDeny")
	if err != nil {
		return err
	}
	folded := strings.ToLower(content)
	for _, marker := range deny {
		if strings.Contains(folded, strings.ToLower(marker)) {
			return errors.New("contribution matches a repository-private marker; inspect locally and sanitize before publication")
		}
	}
	return nil
}

const contributionPatchLimit = 2 << 20

// Read bounded committed history, including intermediate changes and messages.
// No push, network request, external diff or textconv is performed.
func contributionPatch(ctx context.Context, dir, base, head string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", "--no-replace-objects", "log", "--format=%H%n%an <%ae>%n%cn <%ce>%n%B", "--no-notes", "--no-decorate", "--ignore-submodules=none", "--no-show-signature", "--no-color", "--no-ext-diff", "--no-textconv", "--no-renames", "--full-index", "--binary", "-p", base+".."+head, "--")
	cmd.Dir = dir
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err = cmd.Start(); err != nil {
		return "", err
	}
	raw, err := io.ReadAll(io.LimitReader(pipe, contributionPatchLimit+1))
	if err != nil || len(raw) > contributionPatchLimit {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return "", errors.New("contribution history exceeds check limit or cannot be read; split into smaller reviewed changes")
	}
	if err = cmd.Wait(); err != nil {
		return "", err
	}
	return string(raw), nil
}

var unsafePatch = regexp.MustCompile(`(?m)^(?:GIT binary patch|Binary files .* differ|(?:new file mode|new mode|deleted file mode) (?:120000|160000)|index [0-9a-f.]+ (?:120000|160000))$`)

func checkContributionPatch(ctx context.Context, dir, base string, out io.Writer) error {
	if !commitSHA.MatchString(base) {
		return errors.New("patch-check requires a reviewed full upstream base commit SHA")
	}
	consumer, err := gitOutput(ctx, "", "rev-parse", "--show-toplevel")
	if err != nil {
		return errors.New("run patch-check from the downstream Git worktree")
	}
	framework, err := gitOutput(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return errors.New("framework checkout must be a separate Git worktree")
	}
	a, err := os.Stat(strings.TrimSpace(string(consumer)))
	if err != nil {
		return err
	}
	dir = strings.TrimSpace(string(framework))
	b, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if os.SameFile(a, b) {
		return errors.New("cannot contribute code directly from the downstream worktree")
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return err
	}
	headRaw, err := gitOutput(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	head := strings.TrimSpace(string(headRaw))
	if !commitSHA.MatchString(head) {
		return errors.New("invalid framework head")
	}
	for _, ref := range []string{base, head} {
		raw, err := gitOutput(ctx, dir, "show", ref+":go.mod")
		if err != nil || !strings.HasPrefix(strings.TrimSpace(string(raw)), "module "+frameworkModule+"\n") {
			return errors.New("base and head must be StepHarbor framework commits")
		}
	}
	if _, err := gitOutput(ctx, dir, "merge-base", "--is-ancestor", base, head); err != nil {
		return errors.New("reviewed base is not an ancestor of framework HEAD")
	}
	merges, err := gitOutput(ctx, dir, "rev-list", "--min-parents=2", base+".."+head)
	if err != nil {
		return err
	}
	if len(merges) != 0 {
		return errors.New("patch-check requires linear contribution commits; inspect or rebase merges separately")
	}
	status, err := gitOutput(ctx, dir, "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return err
	}
	if len(status) != 0 {
		return errors.New("framework checkout must be clean; review and commit intended changes first")
	}
	patch, err := contributionPatch(ctx, dir, base, head)
	if err != nil {
		return err
	}
	if unsafePatch.MatchString(patch) {
		return errors.New("binary, symlink or submodule changes are not supported by contribution patch-check")
	}
	if err := checkContributionText(ctx, patch); err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "Checked committed history %s..%s; no configured markers found. Review the entire history, licensing and private logic before authorizing a push.\n", base, head)
	return err
}
