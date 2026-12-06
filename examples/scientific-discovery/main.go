package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"stepharbor/examples/internal/demoruntime"
	"stepharbor/src/artifact"
	"stepharbor/src/budget"
	"stepharbor/src/executor"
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
	runtime, closeDB, err := demoruntime.Open(ctx, dir)
	if err != nil {
		return err
	}
	defer closeDB()
	// Separate provider ledger: the runner owns execution idempotency.
	db, err := gorm.Open(sqlite.Open(filepath.Join(dir, "experiments.db")+"?_busy_timeout=5000&_journal_mode=WAL"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return err
	}
	conn, err := db.DB()
	if err != nil {
		return err
	}
	defer conn.Close()
	conn.SetMaxOpenConns(1)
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
	ledger, err := budget.NewSQL(runtime.Base.DB, "research")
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
	parent, err := search.Build("multiround", "1", search.Limits{MaxRounds: 4, MaxPerRound: 5, MaxCandidates: count, RoundTimeout: time.Minute}, researchStrategy(), child, runtime.Join)
	if err != nil {
		return err
	}
	initial := search.State[investigation, hypothesis]{Data: investigation{Ledger: "research", Deadline: time.Now().UTC().Add(2 * time.Minute)}}
	report, err := demoruntime.Run(ctx, runtime, parent, child, "research", initial, 4)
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
