// Process synthetic data in bounded batches and collect the aggregate result.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"stepharbor"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	// Set a deadline for the demo's lifetime and its work.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	// Create an isolated directory for this run's local state.
	dir, err := os.MkdirTemp("", "stepharbor-etl-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	fmt.Println("Source: 128 synthetic records in three phases")
	fmt.Println("Extract -> clean -> double valid integers -> collect results")
	fmt.Println("Outstanding window: 16; maximum batch: 8")
	// Supply three input phases; runETL owns submission windows and batch processing.
	result, err := runETL(ctx, stepharbor.SQLite(filepath.Join(dir, "workflow.db")), []int{16, 96, 16}, func(n int, elapsed time.Duration) {
		fmt.Printf("Phase: %d records in %s\n", n, elapsed.Round(time.Millisecond))
	})
	if err != nil {
		return err
	}
	// Report valid and invalid counts rather than silently discarding bad records.
	fmt.Printf("Records: %d; valid: %d; invalid: %d\n", result.Total, result.Valid, result.Total-result.Valid)
	fmt.Printf("Aggregate: %d; batches: %d\n", result.Sum, result.Batches)
	fmt.Println("ETL complete")
	return nil
}
