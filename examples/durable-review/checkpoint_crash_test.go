package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor"
	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/plugins/storage/sqlite"
	"github.com/liangyt123/stepharbor/src/worker"
	"github.com/liangyt123/stepharbor/src/workflow"
)

// TestCommittedStageSurvivesProcessExit deliberately loses the entire worker
// process *inside* the second handler, before it can commit its result.
func TestCommittedStageSurvivesProcessExit(t *testing.T) {
	const childDir = "STEPHARBOR_TEST_CHECKPOINT_CRASH_DIR"
	const crashCode = 73
	dir := os.Getenv(childDir)
	crash := dir != ""
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if !crash {
		dir = t.TempDir()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCommittedStageSurvivesProcessExit$")
		cmd.Env = append(os.Environ(), childDir+"="+dir)
		output, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != crashCode {
			t.Fatalf("worker did not exit at injected crash: %v\n%s", err, output)
		}
	}
	// Independent observation only. Nothing in the workflow reads this trace,
	// and the replacement worker is never given the initial input or resubmitted.
	tracePath := filepath.Join(dir, "calls")
	trace, err := os.OpenFile(tracePath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer trace.Close()
	phase := "recovery"
	if crash {
		phase = "initial"
	}
	plan, err := workflow.Flow(recordcodec.RecordOptions{}, "checkpoint", "1", func(n int) int { return n },
		workflow.Transform("prepare", func(_ context.Context, n int) (int, error) {
			_, err := fmt.Fprintln(trace, phase, "prepare", n)
			return n * 3, err
		}),
		workflow.Transform("apply", func(_ context.Context, n int) (int, error) {
			if _, err := fmt.Fprintln(trace, phase, "apply", n); err != nil {
				return 0, err
			}
			if crash {
				os.Exit(crashCode) // No App.Close, no result, no lease release.
			}
			return n + 1, nil
		}),
	)
	if err != nil {
		t.Fatal(err)
	}
	app, err := stepharbor.Open(ctx, stepharbor.Config{
		Storage: sqlite.Storage(filepath.Join(dir, "flow.db")), Workers: 1,
		ConfigureWorker: func(_ stepharbor.WorkerInfo, cfg *worker.Config) error {
			cfg.Lease, cfg.Timeout = 2*time.Second, time.Second
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := app.Close(); err != nil {
			t.Errorf("close application: %v", err)
		}
	}()
	handle, err := stepharbor.Bind(app, plan)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if crash {
		if err := handle.Submit(ctx, "run", 7); err != nil {
			t.Fatal(err)
		}
	}
	result, err := handle.Await(ctx, "run")
	if err != nil || result != 22 {
		t.Fatalf("await existing run: got %d, %v; want 22", result, err)
	}
	got, err := os.ReadFile(tracePath)
	if err != nil {
		t.Fatal(err)
	}
	const want = "initial prepare 7\ninitial apply 21\nrecovery apply 21\n"
	if string(got) != want {
		t.Fatalf("unexpected cross-process call sequence:\n%s\nwant:\n%s", got, want)
	}
	t.Logf("observed stage calls:\n%sfinal result: %d", got, result)
}
