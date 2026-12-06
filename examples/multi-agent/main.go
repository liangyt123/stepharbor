// Iteratively revise a proposal using rule-based simulated reviewers.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"stepharbor"
	"stepharbor/src/search"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	// Set a deadline for the demo's lifetime and its work.
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	// Create an isolated directory for this run's local state.
	dir, err := os.MkdirTemp("", "stepharbor-agents-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	// Initialize the shared runtime and its configured storage.
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: stepharbor.SQLite(filepath.Join(dir, "workflow.db")), Workers: 2})
	if err != nil {
		return err
	}
	// Stop the application before releasing its storage.
	defer app.Close()
	// Provide the initial proposal as durable search state.
	initial := discussion{Draft: "release plan"}
	fmt.Println("Proposal:", initial.Draft)
	fmt.Println("Reviewers: correctness and risk (rule-based simulated agents)")
	// Define review roles, the evaluation workflow and the revision policy.
	strategy, child, err := reviewSetup()
	if err != nil {
		return err
	}
	// Bind the bounded review process; the runtime schedules child evaluations.
	handle, err := stepharbor.BindSearch(app, "collaboration", "1", reviewLimits(), strategy, child)
	if err != nil {
		return err
	}
	// Start registered workers; the context controls their lifetime.
	if err := app.Start(ctx); err != nil {
		return err
	}
	// Wait for the joined reviews and revised proposal.
	report, err := handle.Run(ctx, "review", initial)
	if err != nil {
		return err
	}
	for _, feedback := range report.Data.Feedback {
		fmt.Println("Requested change:", feedback)
	}
	fmt.Println("Revised proposal:", report.Data.Draft)
	fmt.Printf("Rounds: %d; reviews: %d\n", report.Round, report.Issued)
	fmt.Printf("Consensus: %t\n", report.Status == search.Converged && report.Data.Approved)
	// Require both workflow convergence and domain approval.
	if report.Status != search.Converged || !report.Data.Approved {
		return fmt.Errorf("review did not reach consensus: %s", report.Status)
	}
	return nil
}
