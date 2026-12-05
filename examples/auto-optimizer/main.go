package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"stepharbor/examples/internal/demoruntime"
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
	runtime, closeDB, err := demoruntime.Open(ctx, dir)
	if err != nil {
		return err
	}
	defer closeDB()
	fmt.Println("Objective: maximize measured throughput of a fixed 48-job SQLite workload")
	fmt.Println("Explore profiles -> refine worker concurrency -> select measured winner")
	p, child, err := plans(runtime.Join)
	if err != nil {
		return err
	}
	report, err := demoruntime.Run(ctx, runtime, p, child, "optimizer", search.State[tuning, trial]{}, 1)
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
