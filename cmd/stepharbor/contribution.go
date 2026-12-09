package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"unicode"
	"unicode/utf8"
)

const upstream = "liangyt123/stepharbor"
const contributionRepo = "github.com/" + upstream
const contributionLimit = 32 << 10
const contributionUsage = `Usage: stepharbor harvest FILE
       stepharbor harvest scan REPORT.json
       stepharbor contribute prepare < AGENT_PROPOSAL.json
       stepharbor contribute list
       stepharbor contribute patch-check FRAMEWORK_DIR BASE_SHA
       stepharbor contribute init|check|preview FILE
       stepharbor contribute issue FILE --reviewed SHA256
       stepharbor contribute pr-preview FILE OWNER:BRANCH
       stepharbor contribute pr FILE OWNER:BRANCH --reviewed SHA256
       stepharbor contribute status issue|pr NUMBER
prepare accepts agent-written JSON, fills the pinned version and schema, and saves a private local proposal with a content-derived ID.
list locates local proposals. init is an optional blank template.
Publication is disabled unless the repository owner explicitly configures allowed kinds:
  git config --local --add stepharbor.contributionAllow bug
Optional literal deny markers: git config --local --add stepharbor.contributionDeny MARKER
Use patch-check before pushing a separate framework branch, and preview or pr-preview before authorized publication. Checks are advisory evidence, not proof of privacy. No automatic upload.`

type proposal struct {
	Schema           int    `json:"schema"`
	Kind             string `json:"kind"`
	Title            string `json:"title"`
	FrameworkVersion string `json:"framework_version"`
	ClosestContract  string `json:"closest_contract"`
	Gap              string `json:"gap"`
	ReuseCase        string `json:"reuse_case"`
	Ownership        string `json:"ownership"`
	Disposition      string `json:"disposition"`
	Reproduction     string `json:"reproduction"`
	Acceptance       string `json:"acceptance"`
}

func loadProposal(path string) (proposal, error) {
	var p proposal
	info, err := os.Lstat(path)
	if err != nil {
		return p, err
	}
	if !info.Mode().IsRegular() || info.Size() > contributionLimit {
		return p, errors.New("proposal must be a regular JSON file of at most 32 KiB")
	}
	f, err := os.Open(path)
	if err != nil {
		return p, err
	}
	defer f.Close()
	return decodeProposal(f)
}

func decodeProposal(r io.Reader) (proposal, error) {
	var p proposal
	raw, err := io.ReadAll(io.LimitReader(r, contributionLimit+1))
	if err != nil || len(raw) > contributionLimit || !utf8.Valid(raw) {
		return p, errors.New("invalid or oversized proposal")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&p); err != nil || d.Decode(new(any)) != io.EOF {
		return p, errors.New("invalid proposal JSON or unknown fields")
	}
	return p, nil
}

func (p proposal) validate() error {
	if p.Schema != 1 {
		return errors.New("unsupported proposal schema")
	}
	switch p.Kind {
	case "capability", "rule", "bug", "documentation":
	default:
		return errors.New("kind must be capability, rule, bug or documentation")
	}
	switch p.Disposition {
	case "extend", "extract", "fix":
	default:
		return errors.New("disposition must be extend, extract or fix; reuse/keep-local needs no upstream proposal")
	}
	for _, field := range []struct{ name, value string }{
		{"title", p.Title}, {"framework_version", p.FrameworkVersion}, {"closest_contract", p.ClosestContract},
		{"gap", p.Gap}, {"reuse_case", p.ReuseCase}, {"ownership", p.Ownership},
		{"reproduction", p.Reproduction}, {"acceptance", p.Acceptance},
	} {
		if strings.TrimSpace(field.value) == "" || strings.ContainsFunc(field.value, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }) {
			return fmt.Errorf("missing or invalid field: %s", field.name)
		}
	}
	if strings.ContainsAny(p.Title, "\r\n\t") || utf8.RuneCountInString(p.Title) > 200 {
		return errors.New("title must be one line, at most 200 characters")
	}
	if strings.ContainsAny(p.FrameworkVersion, " \t\r\n") {
		return errors.New("framework_version must identify the tested version or commit")
	}
	return nil
}

func (p proposal) body() string {
	return fmt.Sprintf("Kind: %s\n\nFramework version: %s\n\nDisposition: %s\n\n## Closest existing contract\n%s\n\n## Gap\n%s\n\n## Independent reuse case\n%s\n\n## Ownership boundary\n%s\n\n## Sanitized minimal reproduction\n%s\n\n## Acceptance evidence / required tests\n%s\n", p.Kind, p.FrameworkVersion, p.Disposition, p.ClosestContract, p.Gap, p.ReuseCase, p.Ownership, p.Reproduction, p.Acceptance)
}

func (p proposal) digest() string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(contributionRepo+"\n"+p.Title+"\n"+p.body())))
}

func reviewProposal(p proposal, reviewed string) error {
	if reviewed != p.digest() {
		return errors.New("review digest mismatch; run contribute preview again and review every field")
	}
	return nil
}

func contribution(ctx context.Context, args []string) error {
	if len(args) == 2 && (args[1] == "--help" || args[1] == "help") {
		fmt.Println(contributionUsage)
		return nil
	}
	if args[0] == "harvest" && len(args) > 2 && args[1] == "scan" {
		return discovery(ctx, args[1:])
	}
	if args[0] == "harvest" {
		args = append([]string{"contribute", "init"}, args[1:]...)
	}
	if len(args) == 1 {
		fmt.Println(contributionUsage)
		return nil
	}
	if args[1] == "list" && len(args) == 2 {
		return listContributions(ctx, os.Stdout)
	}
	if args[1] == "prepare" && len(args) == 2 {
		return prepareContribution(ctx, os.Stdin, os.Stdout)
	}
	if args[1] == "patch-check" && len(args) == 4 {
		return checkContributionPatch(ctx, args[2], args[3], os.Stdout)
	}
	if len(args) < 3 {
		return errors.New(contributionUsage)
	}
	action, path := args[1], args[2]
	switch action {
	case "pr-preview", "pr", "status":
		return contributionRemote(ctx, args[1:], githubAPI, os.Stdout)
	}
	if action == "issue" {
		if len(args) != 5 || args[3] != "--reviewed" {
			return errors.New(contributionUsage)
		}
	} else if len(args) != 3 {
		return errors.New(contributionUsage)
	}
	if action == "init" {
		raw, err := json.MarshalIndent(proposal{Schema: 1, Kind: "capability", Disposition: "extend"}, "", "  ")
		if err != nil {
			return err
		}
		return createFile(path, append(raw, '\n'))
	}
	if action != "check" && action != "preview" && action != "issue" {
		return errors.New(contributionUsage)
	}
	p, err := loadProposal(path)
	if err != nil {
		return err
	}
	if err := p.validate(); err != nil {
		return err
	}
	switch action {
	case "check":
		fmt.Println("Proposal fields valid; human privacy and accuracy review is still required.")
	case "preview":
		fmt.Printf("Public issue destination: %s\nTitle: %s\n\n%s\nReview digest: %s\n", contributionRepo, p.Title, p.body(), p.digest())
	case "issue":
		if err := reviewProposal(p, args[4]); err != nil {
			return err
		}
		if err := authorizeContribution(ctx, p); err != nil {
			return err
		}
		// The reviewed title and body are the only application data passed to gh.
		// Never read source, infer a remote, run a shell or upload attachments.
		cmd := exec.CommandContext(ctx, "gh", "issue", "create", "--repo", contributionRepo, "--title="+p.Title, "--body-file", "-")
		cmd.Env = append(os.Environ(), "GH_HOST=github.com", "GH_PROMPT_DISABLED=1")
		cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(p.body()), os.Stdout, os.Stderr
		return cmd.Run()
	}
	return nil
}
