// Run a normal Go function as a durable task; doubling 21 produces 42.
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
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// Create an isolated directory for this run's local state.
	dir, err := os.MkdirTemp("", "stepharbor-task-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	// Initialize the shared runtime and its configured storage.
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: stepharbor.SQLite(filepath.Join(dir, "app.db"))})
	if err != nil {
		return err
	}
	// Stop the application before releasing its storage.
	defer app.Close()
	// Register the business function with a stable name and version.
	task, err := stepharbor.BindTask(app, "double", "1", func(_ context.Context, n int) (int, error) { return n * 2, nil })
	if err != nil {
		return err
	}
	// Start registered workers; the context controls their lifetime.
	if err := app.Start(ctx); err != nil {
		return err
	}
	// Submit a logical job ID and wait for its persisted result.
	result, err := task.Run(ctx, "job-001", 21)
	if err != nil {
		return err
	}
	fmt.Printf("Result: %d\n", result)
	return nil
}
