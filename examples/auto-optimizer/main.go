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
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	dir, err := os.MkdirTemp("", "stepharbor-optimize-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	// Run one measurement child at a time to avoid competing trials.
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: stepharbor.SQLite(filepath.Join(dir, "workflow.db")), Workers: 1})
	if err != nil {
		return err
	}
	defer app.Close()
	fmt.Println("Objective: maximize measured throughput of a fixed 48-job SQLite workload")
	fmt.Println("Explore profiles -> refine worker concurrency -> select measured winner")
	strategy, child, err := tuningSetup()
	if err != nil {
		return err
	}
	handle, err := stepharbor.BindSearch(app, "optimize", "1", tuningLimits(), strategy, child)
	if err != nil {
		return err
	}
	if err := app.Start(ctx); err != nil {
		return err
	}
	report, err := handle.Run(ctx, "optimizer", tuning{})
	if err != nil {
		return err
	}
	for i, trial := range report.Data.Trials {
		fmt.Printf("Trial %d: workers=%d profile=%s jobs/s=%.2f\n", i+1, trial.Config.Workers, trial.Config.Profile, trial.JobsPerSecond)
	}
	if report.Status != search.Converged || len(report.Data.Trials) != 5 {
		return fmt.Errorf("optimization incomplete: %s", report.Status)
	}
	best := report.Data.Best
	fmt.Printf("Trials: %d\n", report.Issued)
	fmt.Printf("Observed winner: workers=%d profile=%s jobs/s=%.2f\n", best.Config.Workers, best.Config.Profile, best.JobsPerSecond)
	fmt.Println("Local observation only; no global optimum or production SLA is implied.")
	return nil
}
