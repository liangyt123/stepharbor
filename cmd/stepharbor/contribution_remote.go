package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

var headOwner = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}$`)
var headBranch = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_./-]{0,199}$`)
var commitSHA = regexp.MustCompile(`^[a-f0-9]{40}$`)
var reviewSHA = regexp.MustCompile(`^[a-f0-9]{64}$`)

type githubCall func(context.Context, string, string, []byte, string) ([]byte, error)

func githubAPI(ctx context.Context, method, endpoint string, payload []byte, filter string) ([]byte, error) {
	args := []string{"api", "--hostname", "github.com", "--method", method, endpoint, "--jq", filter}
	if payload != nil {
		args = append(args, "--input", "-")
	}
	cmd := exec.CommandContext(ctx, "gh", args...)
	cmd.Env = append(os.Environ(), "GH_HOST=github.com", "GH_PROMPT_DISABLED=1")
	cmd.Stdin, cmd.Stderr = bytes.NewReader(payload), os.Stderr
	return cmd.Output()
}

func parseHead(head string) (owner, branch string, err error) {
	owner, branch, ok := strings.Cut(head, ":")
	if !ok || !headOwner.MatchString(owner) || !headBranch.MatchString(branch) || strings.Contains(branch, "..") {
		return "", "", errors.New("head must be an explicit OWNER:BRANCH (portable Git branch name)")
	}
	for _, component := range strings.Split(branch, "/") {
		if component == "" || strings.HasPrefix(component, ".") || strings.HasSuffix(component, ".") || strings.HasSuffix(component, ".lock") {
			return "", "", errors.New("invalid head branch component")
		}
	}
	if strings.EqualFold(owner, "liangyt123") && branch == "main" {
		return "", "", errors.New("head cannot be upstream main")
	}
	return owner, branch, nil
}

type prRequest struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	Head  string `json:"head"`
	Base  string `json:"base"`
	Draft bool   `json:"draft"`
}

// Digest the exact request and observed remote head. This is a review guard,
// not a server-side compare-and-swap: GitHub creates a PR from a branch ref.
func prDigest(req prRequest, sha string) (string, []byte, error) {
	raw, err := json.Marshal(req)
	if err != nil {
		return "", nil, err
	}
	digest := sha256.Sum256(append([]byte(upstream+"\n"+sha+"\n"), raw...))
	return fmt.Sprintf("%x", digest), raw, nil
}

func contributionRemote(ctx context.Context, args []string, call githubCall, out io.Writer) error {
	if len(args) == 3 && args[0] == "status" {
		number, err := strconv.ParseUint(args[2], 10, 31)
		if err != nil || number == 0 || strconv.FormatUint(number, 10) != args[2] {
			return errors.New("status requires a positive issue or PR number")
		}
		resource, filter := "issues", "{number,title,state,html_url,closed_at}"
		switch args[1] {
		case "issue":
		case "pr":
			resource, filter = "pulls", "{number,title,state,draft,merged,merged_at,html_url,head_sha:.head.sha}"
		default:
			return errors.New(contributionUsage)
		}
		raw, err := call(ctx, "GET", fmt.Sprintf("repos/%s/%s/%d", upstream, resource, number), nil, filter)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, strings.TrimSpace(string(raw)))
		return err
	}
	if !(len(args) == 3 && args[0] == "pr-preview" || len(args) == 5 && args[0] == "pr" && args[3] == "--reviewed") {
		return errors.New(contributionUsage)
	}
	p, err := loadProposal(args[1])
	if err != nil {
		return err
	}
	if err := p.validate(); err != nil {
		return err
	}
	owner, branch, err := parseHead(args[2])
	if err != nil {
		return err
	}
	if args[0] == "pr" {
		if !reviewSHA.MatchString(args[4]) {
			return errors.New("review digest required; run pr-preview first")
		}
		if err := authorizeContribution(ctx, p); err != nil {
			return err
		}
	}
	// Only inspect the explicitly named remote repository; never inspect or push
	// the current business checkout. An ordinary fork retains the upstream name.
	head := owner + ":" + branch
	if !strings.EqualFold(owner+"/stepharbor", upstream) {
		// Require an actual public member of the upstream fork network. Do not
		// send content to a repository simply because it has the same name.
		filter := `.private == false and .fork == true and ((.source.full_name // "") | ascii_downcase) == "` + upstream + `"`
		verified, err := call(ctx, "GET", "repos/"+owner+"/stepharbor", nil, filter)
		if err != nil {
			return err
		}
		if strings.TrimSpace(string(verified)) != "true" {
			return errors.New("head repository is not a public StepHarbor fork")
		}
	}
	raw, err := call(ctx, "GET", "repos/"+owner+"/stepharbor/branches/"+url.PathEscape(branch), nil, ".commit.sha")
	if err != nil {
		return err
	}
	sha := strings.TrimSpace(string(raw))
	if !commitSHA.MatchString(sha) {
		return errors.New("cannot resolve remote head commit")
	}
	req := prRequest{Title: p.Title, Body: p.body(), Head: head, Base: "main", Draft: true}
	digest, payload, err := prDigest(req, sha)
	if err != nil {
		return err
	}
	if args[0] == "pr-preview" {
		_, err := fmt.Fprintf(out, "Draft PR destination: https://github.com/%s\nBase: %s\nHead: %s (%s)\nReview diff: https://github.com/%s/compare/main...%s\nTitle: %s\n\n%s\nReview digest: %s\nReview the actual remote diff before submission; keep the head unchanged.\n", upstream, req.Base, head, sha, upstream, url.PathEscape(head), req.Title, req.Body, digest)
		return err
	}
	if digest != args[4] {
		return errors.New("PR content or remote head changed; run pr-preview again")
	}
	raw, err = call(ctx, "POST", "repos/"+upstream+"/pulls", payload, ".html_url")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, strings.TrimSpace(string(raw)))
	return err
}
