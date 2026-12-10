// Chain two typed string transformations into a durable workflow.
package main

import sqlitequeue "github.com/liangyt123/stepharbor/plugins/storage/sqlite"

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/liangyt123/stepharbor"
	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/workflow"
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
	// These deterministic transformations can share one durable checkpoint.
	plan, err := workflow.Flow(recordcodec.RecordOptions{}, "greeting", "1", func(s string) string { return s },
		workflow.Compute("normalize", func(_ context.Context, s string) (string, error) { return strings.TrimSpace(s), nil }),
		workflow.Compute("greet", func(_ context.Context, s string) (string, error) { return "Hello, " + s + "!", nil }),
	)
	if err != nil {
		return err
	}
	// Execute the durable flow with a scoped runtime.
	result, err := stepharbor.RunFlow(ctx, stepharbor.Config{Storage: sqlitequeue.Storage(filepath.Join(dir, "app.db")), RecordCodec: recordcodec.RecordOptions{}}, plan, "greeting-001", " StepHarbor ")
	if err != nil {
		return err
	}
	fmt.Println(result)
	return nil
}
