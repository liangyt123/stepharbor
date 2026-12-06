// Run bounded synthetic experiments, refine hypotheses and independently reproduce the winner.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"stepharbor"
	"stepharbor/examples/internal/demoruntime"
	"stepharbor/src/artifact"
	"stepharbor/src/budget"
	"stepharbor/src/executor"
	gormqueue "stepharbor/src/queue/gorm"
	"stepharbor/src/search"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	// Set a deadline for the demo's lifetime and its work.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	// Create an isolated directory for this run's local state.
	dir, err := os.MkdirTemp("", "stepharbor-science-")
	if err != nil {
		return err
	}
	// The application and budget share the workflow database, borrowed by App.
	workflowDB, closeDB, err := demoruntime.OpenSQLite(filepath.Join(dir, "workflow.db"))
	if err != nil {
		return err
	}
	defer closeDB()
	// Separate provider ledger: the runner owns execution idempotency.
	db, closeProvider, err := demoruntime.OpenSQLite(filepath.Join(dir, "experiments.db"))
	if err != nil {
		return err
	}
	defer closeProvider()
	if err := db.AutoMigrate(&executionRow{}); err != nil {
		return err
	}
	// Store experiment evidence separately from compact workflow state.
	blobs, err := artifact.NewFilesystem(filepath.Join(dir, "artifacts"), 1<<20)
	if err != nil {
		return err
	}
	// Use a simulated provider with a separate execution ledger.
	url, closeRunner, err := demoruntime.ServeLoopback(executionService(db, blobs))
	if err != nil {
		return err
	}
	defer closeRunner()
	client, err := executor.NewHTTP(url, "", 10*time.Second, 1<<20)
	if err != nil {
		return err
	}
	// Track cumulative experiment spending in durable storage.
	ledger, err := budget.NewSQL(workflowDB, "research")
	if err != nil {
		return err
	}
	if err := ledger.EnsureTables(ctx); err != nil {
		return err
	}
	// Set the domain's total experiment budget.
	const count = 10
	if err := ledger.Create(ctx, "research", budget.Units{Experiments: count}); err != nil {
		return err
	}
	fmt.Println("Objective: minimize a synthetic quadratic score")
	fmt.Println("Strategy: coarse hypotheses -> refine -> fine search -> independent reproduction")
	fmt.Printf("Experiment budget: %d\n", count)
	// Build the child workflow responsible for one experiment and its evidence.
	child, err := researchChild(ledger, client, blobs)
	if err != nil {
		return err
	}
	// Initialize the shared runtime and its configured storage.
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: stepharbor.SQL(gormqueue.Store{DB: workflowDB}, "demo"), Workers: 4})
	if err != nil {
		return err
	}
	// Stop the application before releasing its storage.
	defer app.Close()
	// Bind the domain search strategy with explicit round and candidate limits.
	handle, err := stepharbor.BindSearch(app, "multiround", "1", search.Limits{MaxRounds: 4, MaxPerRound: 5, MaxCandidates: count, RoundTimeout: time.Minute}, researchStrategy(), child)
	if err != nil {
		return err
	}
	// Start registered workers; the context controls their lifetime.
	if err := app.Start(ctx); err != nil {
		return err
	}
	initial := investigation{Ledger: "research", Deadline: time.Now().UTC().Add(2 * time.Minute)}
	// Submit the investigation and wait for its joined results.
	report, err := handle.Run(ctx, "research", initial)
	if err != nil {
		return err
	}
	// Read actual budget spending instead of inferring it from round count.
	snap, err := ledger.Snapshot(ctx, "research")
	if err != nil {
		return err
	}
	fmt.Printf("Rounds: %d; experiments: %d; spent: %d\n", report.Round, report.Issued, snap.Spent.Experiments)
	fmt.Printf("Best candidate: %d; score: %d\n", report.Data.Best.Candidate, report.Data.Best.Score)
	fmt.Printf("Verified: %t\n", report.Data.Verified)
	fmt.Println("Evidence and experiment ledgers:", dir)
	if report.Status != search.Converged || !report.Data.Verified || report.Data.Failed != 0 {
		return fmt.Errorf("investigation incomplete: %s", report.Status)
	}
	return nil
}
