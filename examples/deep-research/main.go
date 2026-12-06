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
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("", "stepharbor-research-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: stepharbor.SQLite(filepath.Join(dir, "workflow.db")), Workers: 1})
	if err != nil {
		return err
	}
	defer app.Close()
	fmt.Println("Question: How should a service improve reliability? (synthetic research)")
	fmt.Println("  Availability -> failure modes / recovery")
	fmt.Println("  Operations   -> monitoring / capacity")
	handle, err := stepharbor.BindTree(app, plans)
	if err != nil {
		return err
	}
	if err := app.Start(ctx); err != nil {
		return err
	}
	// Even a single recursive worker can finish the tree: durable waits
	// release execution capacity instead of blocking the worker.
	report, err := handle.Run(ctx, "root", question{Path: "q", Depth: 2})
	if err != nil {
		return err
	}
	topics := map[string]string{"qaa": "failure modes", "qab": "recovery", "qba": "monitoring", "qbb": "capacity"}
	fmt.Println("Research report (illustrative leaf topics, not retrieved evidence):")
	for _, leaf := range report.Leaves {
		fmt.Printf("  %s: %s\n", leaf, topics[leaf])
	}
	fmt.Printf("Research complete: %d leaves\n", len(report.Leaves))
	return nil
}
