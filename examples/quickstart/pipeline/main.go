// Chain two typed string transformations into a durable workflow.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"stepharbor"
	"stepharbor/src/workflow"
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
	dir, err := os.MkdirTemp("", "stepharbor-pipeline-")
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
	// Declare the ordered transformations: trim whitespace, then add a greeting.
	plan, err := workflow.Linear("greeting", "1", func(s string) string { return s },
		workflow.LinearStep[string]{Name: "normalize", Run: func(_ context.Context, s string) (string, error) { return strings.TrimSpace(s), nil }},
		workflow.LinearStep[string]{Name: "greet", Run: func(_ context.Context, s string) (string, error) { return "Hello, " + s + "!", nil }},
	)
	if err != nil {
		return err
	}
	// Register the plan so the application can create its worker.
	greeting, err := stepharbor.Bind(app, plan)
	if err != nil {
		return err
	}
	// Start registered workers; the context controls their lifetime.
	if err := app.Start(ctx); err != nil {
		return err
	}
	// Submit the input and await the result of both steps.
	result, err := greeting.Run(ctx, "greeting-001", " StepHarbor ")
	if err != nil {
		return err
	}
	fmt.Println(result)
	return nil
}
