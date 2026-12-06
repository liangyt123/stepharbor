// Recursively split a synthetic question and collect its leaf topics.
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
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	// Create an isolated directory for this run's local state.
	dir, err := os.MkdirTemp("", "stepharbor-research-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	// Initialize the shared runtime and its configured storage.
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: stepharbor.SQLite(filepath.Join(dir, "workflow.db")), Workers: 1})
	if err != nil {
		return err
	}
	// Stop the application before releasing its storage.
	defer app.Close()
	fmt.Println("Question: How should a service improve reliability? (synthetic research)")
	fmt.Println("  Availability -> failure modes / recovery")
	fmt.Println("  Operations   -> monitoring / capacity")
	// Register the root and recursive child plans against the application's join backend.
	handle, err := stepharbor.BindTree(app, plans)
	if err != nil {
		return err
	}
	// Start registered workers; the context controls their lifetime.
	if err := app.Start(ctx); err != nil {
		return err
	}
	// Even a single recursive worker can finish the tree: durable waits
	// release execution capacity instead of blocking the worker.
	report, err := handle.Run(ctx, "root", question{Path: "q", Depth: 2})
	if err != nil {
		return err
	}
	// Translate the synthetic leaf identities into human-readable research topics.
	topics := map[string]string{"qaa": "failure modes", "qab": "recovery", "qba": "monitoring", "qbb": "capacity"}
	fmt.Println("Research report (illustrative leaf topics, not retrieved evidence):")
	for _, leaf := range report.Leaves {
		fmt.Printf("  %s: %s\n", leaf, topics[leaf])
	}
	fmt.Printf("Research complete: %d leaves\n", len(report.Leaves))
	return nil
}
