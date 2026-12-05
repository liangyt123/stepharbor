package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"stepharbor/examples/internal/demoruntime"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	dir, err := os.MkdirTemp("", "stepharbor-etl-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	runtime, closeDB, err := demoruntime.Open(ctx, dir)
	if err != nil {
		return err
	}
	defer closeDB()
	fmt.Println("Source: 128 synthetic records in three phases")
	fmt.Println("Extract -> clean -> double valid integers -> collect results")
	fmt.Println("Outstanding window: 16; maximum batch: 8")
	result, err := runETL(ctx, runtime.Base, []int{16, 96, 16}, func(n int, elapsed time.Duration) {
		fmt.Printf("Phase: %d records in %s\n", n, elapsed.Round(time.Millisecond))
	})
	if err != nil {
		return err
	}
	fmt.Printf("Records: %d; valid: %d; invalid: %d\n", result.Total, result.Valid, result.Total-result.Valid)
	fmt.Printf("Aggregate: %d; batches: %d\n", result.Sum, result.Batches)
	fmt.Println("ETL complete")
	return nil
}
