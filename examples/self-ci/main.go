package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"stepharbor"
	"stepharbor/src/search"
	"stepharbor/src/workflow"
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

func commands(name string) ([]string, bool) {
	switch name {
	case "vet":
		return []string{"vet", "./..."}, true
	case "core-tests":
		return []string{"test", "-short", "-count=1", "-timeout=2m", "./src/workflow", "./src/search", "./src/orchestration"}, true
	case "api-tests":
		return []string{"test", "-short", "-count=1", "-timeout=2m", "."}, true
	default:
		return nil, false
	}
}

func execute(ctx context.Context, c check, dir string) verdict {
	v := verdict{Name: c.Name}
	args, ok := commands(c.Name)
	if !ok {
		v.Detail = "unknown check"
		return v
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	file, err := os.Create(filepath.Join(dir, c.Name+".log"))
	if err != nil {
		v.Detail = err.Error()
		return v
	}
	defer file.Close()
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Stdout, cmd.Stderr = file, file
	err = cmd.Run()
	if err != nil {
		v.Detail = err.Error()
		return v
	}
	v.Passed = true
	return v
}

func strategy() search.Strategy[report, input, verdict] {
	return search.Strategy[report, input, verdict]{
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

func run(ctx context.Context, dir string) error {
	child, err := workflow.Build(workflow.Spec[input, verdict]{
		Name: "self-ci-check", Version: "1", Start: "execute",
		Result: func(s input) verdict { return s.Result },
		Steps: map[string]workflow.Step[input]{"execute": {Run: func(ctx context.Context, _ workflow.StepContext, s input) (workflow.Outcome[input], error) {
			s.Result = execute(ctx, s.Check, dir)
			return workflow.Complete(s), nil
		}}},
	})
	if err != nil {
		return err
	}
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: stepharbor.SQLite(filepath.Join(dir, "workflow.db")), Workers: 2})
	if err != nil {
		return err
	}
	defer app.Close()
	limits := search.Limits{MaxRounds: 1, MaxPerRound: 3, MaxCandidates: 3, RoundTimeout: 7 * time.Minute}
	handle, err := stepharbor.BindSearch(app, "self-ci", "1", limits, strategy(), child)
	if err != nil {
		return err
	}
	if err := app.Start(ctx); err != nil {
		return err
	}
	result, err := handle.Run(ctx, "checks", report{Checks: []check{{Name: "vet"}, {Name: "core-tests"}, {Name: "api-tests"}}})
	if err != nil {
		return err
	}
	for _, v := range result.Data.Results {
		fmt.Printf("SELF_CI check=%s passed=%t detail=%q\n", v.Name, v.Passed, v.Detail)
	}
	if !approved(result) {
		return errors.New("self-CI gate: BLOCKED")
	}
	fmt.Println("SELF_CI gate=APPROVED")
	return nil
}

func main() {
	dir, err := os.MkdirTemp("", "stepharbor-self-ci-")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("Self-CI artifacts:", dir)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	if err := run(ctx, dir); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}
