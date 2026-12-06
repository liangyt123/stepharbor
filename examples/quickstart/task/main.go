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
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("", "stepharbor-task-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: stepharbor.SQLite(filepath.Join(dir, "app.db"))})
	if err != nil {
		return err
	}
	defer app.Close()
	task, err := stepharbor.BindTask(app, "double", "1", func(_ context.Context, n int) (int, error) { return n * 2, nil })
	if err != nil {
		return err
	}
	if err := app.Start(ctx); err != nil {
		return err
	}
	result, err := task.Run(ctx, "job-001", 21)
	if err != nil {
		return err
	}
	fmt.Printf("Result: %d\n", result)
	return nil
}
