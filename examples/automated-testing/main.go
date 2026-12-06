// Run a staged test matrix against a simulated remote runner, then evaluate a release gate.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"stepharbor"
	"stepharbor/examples/internal/demoruntime"
	"stepharbor/src/artifact"
	"stepharbor/src/executor"
	"stepharbor/src/search"
)

// The business entry point: describe the release, run the matrix, read the report.
func main() {
	regression := flag.Bool("regression", false, "introduce a failing assertion")
	outage := flag.Bool("outage", false, "introduce a persistent infrastructure failure")
	flag.Parse()
	if *regression && *outage {
		log.Fatal("choose either -regression or -outage")
	}
	// Set a deadline for the demo's lifetime and its work.
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	// Describe the release stages, test cases, environments and injected failures.
	pipeline := demoPipeline(*regression, *outage)
	report, dir, err := runPipeline(ctx, pipeline)
	if err != nil {
		log.Fatal(err)
	}
	printReport(report)
	fmt.Println("Evidence and SQLite checkpoints:", dir)
	// Translate the domain gate decision into a process exit code.
	if !ReleaseGate(report) {
		os.Exit(1)
	}
}

func demoPipeline(regression, outage bool) Pipeline {
	// Declare stage dependencies and the test matrix as ordinary domain data.
	p := Pipeline{
		Revision: "commit-001",
		Deadline: time.Now().UTC().Add(45 * time.Second),
		Stages: []Stage{
			{Name: "unit", Environments: []string{"linux", "windows"}, RetryInfrastructure: true, Cases: []TestCase{
				{ID: "basic", Input: "1", Want: 1},
				{ID: "transient", Input: "2", Want: 2},
				{ID: "negative", Input: "-3", Want: -3},
				{ID: "zero", Input: "0", Want: 0},
			}},
			{Name: "integration", Environments: []string{"linux", "windows"}, Cases: []TestCase{
				{ID: "boundary", Input: "0", Want: 0},
				{ID: "signed", Input: "+42", Want: 42},
			}},
			{Name: "e2e", Environments: []string{"linux", "windows"}, Cases: []TestCase{
				{ID: "release-check", Input: "2026", Want: 2026},
			}},
		},
	}
	if regression {
		p.Stages[0].Cases[0].Want = 9
	}
	if outage {
		p.Stages[0].Cases[1].ID = "unavailable"
	}
	return p
}

func runPipeline(ctx context.Context, p Pipeline) (search.State[Pipeline, MatrixCase], string, error) {
	var zero search.State[Pipeline, MatrixCase]
	if err := validatePipeline(p); err != nil {
		return zero, "", err
	}
	// Create an isolated directory for this run's local state.
	dir, err := os.MkdirTemp("", "stepharbor-testing-")
	if err != nil {
		return zero, "", err
	}
	// Persist test evidence outside the workflow checkpoint.
	blobs, err := artifact.NewFilesystem(filepath.Join(dir, "artifacts"), 1<<20)
	if err != nil {
		return zero, dir, err
	}
	// Create a simulated runner with its own execution records.
	remote := &matrixRunner{records: map[string]testExecution{}, blobs: blobs}
	url, closeRunner, err := demoruntime.ServeLoopback(remote)
	if err != nil {
		return zero, dir, err
	}
	defer closeRunner()
	client, err := executor.NewHTTP(url, "", 5*time.Second, 1<<20)
	if err != nil {
		return zero, dir, err
	}
	// Define the workflow for a single remote test attempt.
	child, err := MatrixChild(client, blobs)
	if err != nil {
		return zero, dir, err
	}
	// Initialize the shared runtime and its configured storage.
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: stepharbor.SQLite(filepath.Join(dir, "workflow.db")), Workers: 4, OnError: func(err error) { log.Print(err) }})
	if err != nil {
		return zero, dir, err
	}
	// Stop the application before releasing its storage.
	defer app.Close()
	// Bound the number of rounds and test attempts, including infrastructure retries.
	limits := search.Limits{MaxRounds: len(p.Stages) * 2, MaxPerRound: 64, MaxCandidates: len(p.Stages) * 128, RoundTimeout: 15 * time.Second}
	// Register the domain stage strategy and child workflow with the durable runtime.
	pipeline, err := stepharbor.BindSearch(app, "test-pipeline", "1", limits, MatrixStrategy(), child)
	if err != nil {
		return zero, dir, err
	}
	// Start registered workers; the context controls their lifetime.
	if err := app.Start(ctx); err != nil {
		return zero, dir, err
	}
	// Submit the release matrix and wait for the complete joined state.
	result, err := pipeline.Run(ctx, "release", p)
	return result, dir, err
}

func printReport(report search.State[Pipeline, MatrixCase]) {
	p := report.Data
	fmt.Printf("Pipeline: %s (simulated runner)\n", p.Revision)
	// Keep the latest verdict per case while reporting historical attempts.
	latest := make(map[matrixKey]MatrixResult)
	for _, r := range p.History {
		latest[resultKey(r)] = r
		fmt.Printf("  %-11s %-7s %-14s attempt=%d %s\n", r.Stage, r.Environment, r.CaseID, r.Attempt, r.Outcome)
	}
	fmt.Println("Stage summary:")
	for _, stage := range p.Stages {
		passed, executed := 0, 0
		for _, environment := range stage.Environments {
			for _, c := range stage.Cases {
				if r, ok := latest[matrixKey{stage.Name, environment, c.ID}]; ok {
					executed++
					if r.Outcome == Pass {
						passed++
					}
				}
			}
		}
		if executed == 0 {
			fmt.Printf("%-12s SKIPPED\n", stage.Name)
		} else {
			fmt.Printf("%-12s %d/%d passed\n", stage.Name, passed, len(stage.Environments)*len(stage.Cases))
		}
	}
	fmt.Printf("Rounds: %d; attempts: %d; search status: %s\n", report.Round, report.Issued, report.Status)
	if ReleaseGate(report) {
		fmt.Println("Release: APPROVED")
	} else {
		fmt.Println("Release: BLOCKED")
	}
}
