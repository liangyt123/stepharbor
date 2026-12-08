// Run a normal Go function as a durable task; doubling 21 produces 42.
package main

import recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
import appstorage "github.com/liangyt123/stepharbor/plugins/storage/application"

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/liangyt123/stepharbor"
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
	// Run a durable function with an explicit database and stable job identity.
	result, err := stepharbor.RunTask(ctx,
		stepharbor.Config{Storage: appstorage.SQLite(filepath.Join(dir, "app.db")), RecordCodec: recordcodec.RecordOptions{}},
		"double", "1", "job-001", 21,
		func(_ context.Context, n int) (int, error) { return n * 2, nil },
	)
	if err != nil {
		return err
	}
	fmt.Printf("Result: %d\n", result)
	return nil
}
