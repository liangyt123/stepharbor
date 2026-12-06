// Evaluate fictional market news through bounded, point-in-time evidence analysis.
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
	dir, err := os.MkdirTemp("", "stepharbor-market-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	// Load synthetic companies, evidence and a fixed decision time.
	catalog, initial := demoCatalog()
	fmt.Println("Synthetic news: memory supply cut")
	fmt.Println("Decision time:", initial.AsOf.Format(time.RFC3339))
	fmt.Println("Analyze: company exposure -> mechanisms -> counterevidence -> pricing expectations")
	// Build an evaluation workflow for one candidate.
	child, err := catalog.Child()
	if err != nil {
		return err
	}
	// Execute the complete bounded search using a scoped runtime.
	report, err := stepharbor.RunSearch(ctx, stepharbor.Config{Storage: stepharbor.SQLite(filepath.Join(dir, "workflow.db")), Workers: 3}, "market", "1", search.Limits{MaxRounds: 3, MaxPerRound: 3, MaxCandidates: 9, RoundTimeout: 20 * time.Second}, catalog.Strategy(), child, "market", initial)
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
