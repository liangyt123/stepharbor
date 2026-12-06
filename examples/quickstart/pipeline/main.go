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
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("", "stepharbor-pipeline-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: stepharbor.SQLite(filepath.Join(dir, "app.db"))})
	if err != nil {
		return err
	}
	defer app.Close()
	plan, err := workflow.Linear("greeting", "1", func(s string) string { return s },
		workflow.LinearStep[string]{Name: "normalize", Run: func(_ context.Context, s string) (string, error) { return strings.TrimSpace(s), nil }},
		workflow.LinearStep[string]{Name: "greet", Run: func(_ context.Context, s string) (string, error) { return "Hello, " + s + "!", nil }},
	)
	if err != nil {
		return err
	}
	greeting, err := stepharbor.Bind(app, plan)
	if err != nil {
		return err
	}
	if err := app.Start(ctx); err != nil {
		return err
	}
	result, err := greeting.Run(ctx, "greeting-001", " StepHarbor ")
	if err != nil {
		return err
	}
	fmt.Println(result)
	return nil
}
