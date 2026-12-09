// Run actual repository checks and fail the gate if any verdict is missing or unsuccessful.
package main

import sqlitequeue "github.com/liangyt123/stepharbor/plugins/storage/sqlite"

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/liangyt123/stepharbor"
	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/search"
	"github.com/liangyt123/stepharbor/src/worker"
	"github.com/liangyt123/stepharbor/src/workflow"
)

type check struct {
	Name string
}

type verdict struct {
	Name   string
	Passed bool
	Detail string
}

type input struct {
	Check  check
	Result verdict
}

type report struct {
	Checks  []check
	Results []verdict
	Done    bool
}

func matrix(target string) ([]check, error) {
	switch target {
	case "go":
		return []check{{Name: "vet"}, {Name: "core-tests"}, {Name: "api-tests"}}, nil
	case "website":
		return []check{{Name: "website-static"}, {Name: "website-desktop"}, {Name: "website-mobile390"}, {Name: "website-mobile320"}}, nil
	default:
		return nil, fmt.Errorf("unknown target %q", target)
	}
}

// Map stable check names to fixed command arguments; never execute arbitrary input as shell code.
func commands(name string) ([]string, bool) {
	switch name {
	case "vet":
		return []string{"go", "vet", "./..."}, true
	case "core-tests":
		return []string{"go", "test", "-short", "-count=1", "-timeout=2m", "./src/workflow", "./src/search", "./src/orchestration"}, true
	case "api-tests":
		return []string{"go", "test", "-short", "-count=1", "-timeout=2m", "."}, true
	case "website-static":
		return []string{"python3", "tests/website/check.py", "static"}, true
	case "website-desktop":
		return []string{"python3", "tests/website/check.py", "desktop"}, true
	case "website-mobile390":
		return []string{"python3", "tests/website/check.py", "mobile390"}, true
	case "website-mobile320":
		return []string{"python3", "tests/website/check.py", "mobile320"}, true
	default:
		return nil, false
	}
}

// Run one bounded subprocess, preserve its output log and return a domain verdict.
func execute(ctx context.Context, c check, dir string) verdict {
	v := verdict{Name: c.Name}
	args, ok := commands(c.Name)
	if !ok {
		v.Detail = "unknown check"
		return v
	}
	// Set a deadline for the demo's lifetime and its work.
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	file, err := os.Create(filepath.Join(dir, c.Name+".log"))
	if err != nil {
		v.Detail = err.Error()
		return v
	}
	defer file.Close()
	// Execute the allowlisted tool directly; cancellation bounds the command context.
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Stdout, cmd.Stderr = file, file
	err = cmd.Run()
	if err != nil {
		v.Detail = err.Error()
		return v
	}
	v.Passed = true
	return v
}

// Define fan-out and result aggregation separately from the execution engine.
func strategy() search.Strategy[report, input, verdict] {
	return search.Strategy[report, input, verdict]{
		// Convert the requested checks into a bounded batch of child inputs.
		Generate: func(_ context.Context, s report, limit int) ([]input, error) {
			if len(s.Checks) == 0 || len(s.Checks) > limit {
				return nil, errors.New("invalid check matrix")
			}
			out := make([]input, len(s.Checks))
			for i, c := range s.Checks {
				out[i] = input{Check: c}
			}
			return out, nil
		},
		// Join results by identity and convert failed or cancelled children into failed verdicts.
		Update: func(_ context.Context, s report, rows []search.Evaluation[input, verdict]) (report, error) {
			if len(rows) != len(s.Checks) {
				return s, errors.New("incomplete check matrix")
			}
			s.Results = make([]verdict, len(rows))
			for i, row := range rows {
				name := s.Checks[i].Name
				if row.Candidate.Check.Name != name {
					return s, errors.New("check identity mismatch")
				}
				if row.Failed || row.Cancelled {
					s.Results[i] = verdict{Name: name, Detail: row.Error}
					continue
				}
				if row.Value.Name != name {
					return s, errors.New("result identity mismatch")
				}
				s.Results[i] = row.Value
			}
			s.Done = true
			return s, nil
		},
		Stop: func(s report) bool { return s.Done },
	}
}

// Fail closed on incomplete, timed-out or unsuccessful checks.
func approved(s search.State[report, input]) bool {
	if s.Status != search.Converged || !s.Data.Done || len(s.Data.Checks) == 0 || len(s.Data.Results) != len(s.Data.Checks) {
		return false
	}
	for i, v := range s.Data.Results {
		if !v.Passed || v.Name != s.Data.Checks[i].Name {
			return false
		}
	}
	return true
}

func run(ctx context.Context, dir string, checks []check, runner func(context.Context, check, string) verdict) error {
	// Build the reusable child workflow that executes one real check.
	child, err := workflow.Build(workflow.Spec[input, verdict]{Codec: recordcodec.RecordOptions{}, Name: "self-ci-check", Version: "1", Start: "execute",
		Result: func(s input) verdict { return s.Result },
		Steps: map[string]workflow.Step[input]{"execute": {Run: func(ctx context.Context, _ workflow.StepContext, s input) (workflow.Outcome[input], error) {
			s.Result = runner(ctx, s.Check, dir)
			return workflow.Complete(s), nil
		}}},
	})
	if err != nil {
		return err
	}
	// Allow one bounded round containing the selected check matrix.
	limits := search.Limits{MaxRounds: 1, MaxPerRound: len(checks), MaxCandidates: len(checks), RoundTimeout: 7 * time.Minute}
	// Run a bounded check matrix using the scoped application API.
	result, err := stepharbor.RunSearch(ctx, stepharbor.Config{Storage: sqlitequeue.Storage(filepath.Join(dir, "workflow.db")), Workers: 2, ConfigureWorker: func(info stepharbor.WorkerInfo, cfg *worker.Config) error {
		if info.Role == stepharbor.ChildWorker {
			cfg.Timeout = 3*time.Minute + 10*time.Second
			cfg.Lease = 4 * time.Minute
			cfg.Recovery.MaxAttempts = 1
		}
		return nil
	}, RecordCodec: recordcodec.RecordOptions{}}, "self-ci", "2", limits, strategy(), child, "checks", report{Checks: checks})
	if err != nil {
		return err
	}
	for _, v := range result.Data.Results {
		fmt.Printf("SELF_CI check=%s passed=%t detail=%q\n", v.Name, v.Passed, v.Detail)
	}
	if !approved(result) {
		return errors.New("self-CI checks unsuccessful or incomplete; inspect artifacts")
	}
	return nil
}

// artifactDirectory keeps Self-CI diagnostics under GitHub's uploadable
// runner temp directory while retaining a portable local fallback.
func artifactDirectory() (string, error) {
	root := os.Getenv("RUNNER_TEMP")
	if root == "" {
		root = os.TempDir()
	}
	return os.MkdirTemp(root, "stepharbor-self-ci-")
}

func main() {
	target := flag.String("target", "go", "check matrix: go, website, review-plan or review")
	base := flag.String("base", "HEAD", "review base; compare with the current staged tree")
	roles := flag.String("roles", "", "explicit comma-separated review roles: architecture,reliability,security,tests")
	flag.Parse()
	if flag.NArg() != 0 {
		log.Fatal("unexpected positional arguments")
	}
	if *target != "review" && *roles != "" {
		log.Fatal("--roles is only valid for --target review")
	}
	if *target == "review-plan" {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := printReviewPlan(ctx, *base, os.Stdout); err != nil {
			log.Fatal(err)
		}
		return
	}
	var checks []check
	var err error
	if *target == "review" {
		checks, err = selectedReviewChecks(*roles)
	} else {
		checks, err = matrix(*target)
	}
	if err != nil {
		log.Fatal(err)
	}
	// Create an isolated directory for this run's local state.
	dir, err := artifactDirectory()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("Self-CI artifacts:", dir)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	runner := execute
	if *target == "review" {
		model, err := openReviewModel()
		if err != nil {
			log.Fatal(err)
		}
		snapshot, err := snapshotReview(ctx, ".", *base)
		if err != nil {
			log.Fatal(err)
		}
		runner = func(ctx context.Context, c check, dir string) verdict {
			return snapshot.execute(ctx, c, dir, model)
		}
	}
	if err := run(ctx, dir, checks, runner); err != nil {
		log.Print(err)
		os.Exit(1)
	}
	if *target == "review" {
		fmt.Println("SELF_CI review=COMPLETED (findings require independent verification)")
	} else {
		fmt.Println("SELF_CI gate=APPROVED")
	}
}
