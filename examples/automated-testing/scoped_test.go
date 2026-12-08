package main

import recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
import appstorage "github.com/liangyt123/stepharbor/plugins/storage/application"

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/examples/internal/demoruntime"
	"github.com/liangyt123/stepharbor/plugins/artifact"
	"github.com/liangyt123/stepharbor/plugins/executor"
	"github.com/liangyt123/stepharbor/src/search"
)

func runPipeline(ctx context.Context, p Pipeline) (search.State[Pipeline, MatrixCase], string, error) {
	var zero search.State[Pipeline, MatrixCase]
	if err := validatePipeline(p); err != nil {
		return zero, "", err
	}
	// Create an isolated directory for this run's local state.
	dir, err := os.MkdirTemp("", "stepharbor-testing-")
	if err != nil {
		return zero, "", err
	}
	// Persist test evidence outside the workflow checkpoint.
	blobs, err := artifact.NewFilesystem(filepath.Join(dir, "artifacts"), 1<<20)
	if err != nil {
		return zero, dir, err
	}
	// Create a simulated runner with its own execution records.
	remote := &matrixRunner{records: map[string]testExecution{}, blobs: blobs}
	url, closeRunner, err := demoruntime.ServeLoopback(remote)
	if err != nil {
		return zero, dir, err
	}
	defer closeRunner()
	client, err := executor.NewHTTP(url, "", 5*time.Second, 1<<20)
	if err != nil {
		return zero, dir, err
	}
	// Define the workflow for a single remote test attempt.
	child, err := matrixChild(client, blobs)
	if err != nil {
		return zero, dir, err
	}
	// Bound the number of rounds and test attempts, including infrastructure retries.
	limits := search.Limits{MaxRounds: len(p.Stages) * 2, MaxPerRound: 64, MaxCandidates: len(p.Stages) * 128, RoundTimeout: 15 * time.Second}
	// Execute the complete bounded search using a scoped runtime.
	result, err := stepharbor.RunSearch(ctx, stepharbor.Config{Storage: appstorage.SQLite(filepath.Join(dir, "workflow.db")), Workers: 4, OnError: func(err error) { log.Print(err) }, RecordCodec: recordcodec.RecordOptions{}}, "test-pipeline", "1", limits, matrixStrategy(), child, "release", p)
	return result, dir, err
}
