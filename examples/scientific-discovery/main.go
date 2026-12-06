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
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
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
	blobs, err := artifact.NewFilesystem(filepath.Join(dir, "artifacts"), 1<<20)
	if err != nil {
		return err
	}
	url, closeRunner, err := demoruntime.ServeLoopback(executionService(db, blobs))
	if err != nil {
		return err
	}
	defer closeRunner()
	client, err := executor.NewHTTP(url, "", 10*time.Second, 1<<20)
	if err != nil {
		return err
	}
	ledger, err := budget.NewSQL(workflowDB, "research")
	if err != nil {
		return err
	}
	if err := ledger.EnsureTables(ctx); err != nil {
		return err
	}
	const count = 10
	if err := ledger.Create(ctx, "research", budget.Units{Experiments: count}); err != nil {
		return err
	}
	fmt.Println("Objective: minimize a synthetic quadratic score")
	fmt.Println("Strategy: coarse hypotheses -> refine -> fine search -> independent reproduction")
	fmt.Printf("Experiment budget: %d\n", count)
	child, err := researchChild(ledger, client, blobs)
	if err != nil {
		return err
	}
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: stepharbor.SQL(gormqueue.Store{DB: workflowDB}, "demo"), Workers: 4})
	if err != nil {
		return err
	}
	defer app.Close()
	handle, err := stepharbor.BindSearch(app, "multiround", "1", search.Limits{MaxRounds: 4, MaxPerRound: 5, MaxCandidates: count, RoundTimeout: time.Minute}, researchStrategy(), child)
	if err != nil {
		return err
	}
	if err := app.Start(ctx); err != nil {
		return err
	}
	initial := investigation{Ledger: "research", Deadline: time.Now().UTC().Add(2 * time.Minute)}
	report, err := handle.Run(ctx, "research", initial)
	if err != nil {
		return err
	}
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
