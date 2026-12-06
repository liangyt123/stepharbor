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
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	dir, err := os.MkdirTemp("", "stepharbor-agents-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: stepharbor.SQLite(filepath.Join(dir, "workflow.db")), Workers: 2})
	if err != nil {
		return err
	}
	defer app.Close()
	initial := discussion{Draft: "release plan"}
	fmt.Println("Proposal:", initial.Draft)
	fmt.Println("Reviewers: correctness and risk (rule-based simulated agents)")
	strategy, child, err := reviewSetup()
	if err != nil {
		return err
	}
	handle, err := stepharbor.BindSearch(app, "collaboration", "1", reviewLimits(), strategy, child)
	if err != nil {
		return err
	}
	if err := app.Start(ctx); err != nil {
		return err
	}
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
	if report.Status != search.Converged || !report.Data.Approved {
		return fmt.Errorf("review did not reach consensus: %s", report.Status)
	}
	return nil
}
