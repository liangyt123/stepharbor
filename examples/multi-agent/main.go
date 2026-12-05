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
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	dir, err := os.MkdirTemp("", "stepharbor-agents-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	runtime, closeDB, err := demoruntime.Open(ctx, dir)
	if err != nil {
		return err
	}
	defer closeDB()
	initial := discussion{Draft: "release plan"}
	fmt.Println("Proposal:", initial.Draft)
	fmt.Println("Reviewers: correctness and risk (rule-based simulated agents)")
	p, child, err := plans(runtime.Join)
	if err != nil {
		return err
	}
	report, err := demoruntime.Run(ctx, runtime, p, child, "review", search.State[discussion, proposal]{Data: initial}, 2)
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
