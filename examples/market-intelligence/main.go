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
	dir, err := os.MkdirTemp("", "stepharbor-market-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	runtime, closeDB, err := demoruntime.Open(ctx, dir)
	if err != nil {
		return err
	}
	defer closeDB()
	catalog, initial := demoCatalog()
	fmt.Println("Synthetic news: memory supply cut")
	fmt.Println("Decision time:", initial.AsOf.Format(time.RFC3339))
	fmt.Println("Analyze: company exposure -> mechanisms -> counterevidence -> pricing expectations")
	child, err := catalog.Child()
	if err != nil {
		return err
	}
	parent, err := search.Build("market", "1", search.Limits{MaxRounds: 3, MaxPerRound: 3, MaxCandidates: 9, RoundTimeout: 20 * time.Second}, catalog.Strategy(), child, runtime.Join)
	if err != nil {
		return err
	}
	report, err := demoruntime.Run(ctx, runtime, parent, child, "market", search.State[Report, Hypothesis]{Data: initial}, 3)
	if err != nil {
		return err
	}
	fmt.Println("Impact report (fictional companies; not a price forecast):")
	for _, a := range report.Data.Assessments {
		fmt.Printf("  %-10s %-10s pricing=%s evidence=%v\n", a.Company.Symbol, a.Direction, a.PricingContext, a.EvidenceIDs)
	}
	fmt.Printf("Rounds: %d; evaluations: %d\n", report.Round, report.Issued)
	if report.Status != search.Converged || report.Data.Failed != 0 {
		return fmt.Errorf("analysis incomplete: %s", report.Status)
	}
	return nil
}
