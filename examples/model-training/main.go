package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"stepharbor"
	"stepharbor/src/artifact"
	"stepharbor/src/resource"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("", "stepharbor-training-")
	if err != nil {
		return err
	}
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: stepharbor.SQLite(filepath.Join(dir, "workflow.db")), Workers: 2})
	if err != nil {
		return err
	}
	defer app.Close()
	blobs, err := artifact.NewFilesystem(filepath.Join(dir, "artifacts"), 1<<20)
	if err != nil {
		return err
	}
	const gib = int64(1 << 30)
	configs := []config{{"a", 4 * gib, 1}, {"b", 4 * gib, 2}, {"c", 4 * gib, 3}, {"d", 4 * gib, 4}}
	capacity, err := resource.NewBudget(8 * gib)
	if err != nil {
		return err
	}
	remote := &provider{executions: map[string]execution{}, submitted: make(chan execution, len(configs))}
	p, err := plan(remote, blobs)
	if err != nil {
		return err
	}
	handle, err := stepharbor.Bind(app, p)
	if err != nil {
		return err
	}
	if err := app.Start(ctx); err != nil {
		return err
	}
	fmt.Println("Training: four synthetic configurations; estimated capacity 8 GiB (no real GPU)")
	items := make([]stepharbor.Submission[trainingState], 0, len(configs))
	for _, c := range configs {
		fmt.Printf("Submit model %s: rate=%d, estimated memory=4 GiB\n", c.ID, c.Rate)
		items = append(items, stepharbor.Submission[trainingState]{ID: c.ID, Input: trainingState{Config: c, Deadline: time.Now().UTC().Add(time.Minute)}})
	}
	if err := handle.SubmitBatch(ctx, items); err != nil {
		return err
	}
	deliver := func(ctx context.Context, req request) error {
		if req.Job != handle.JobID(req.Config.ID) {
			return fmt.Errorf("unexpected callback job identity")
		}
		return handle.Signal(ctx, req.Config.ID, req.Key, []byte("ready"))
	}
	var wg sync.WaitGroup
	defer wg.Wait()
	errs := make(chan error, len(configs))
	for range configs {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case e := <-remote.submitted:
			wg.Add(1)
			go func(e execution) {
				defer wg.Done()
				errs <- func() error {
					free, err := capacity.Acquire(ctx, e.Request.Config.Memory)
					if err != nil {
						return err
					}
					defer free()
					fmt.Println("Admitted model:", e.Request.Config.ID)
					return finishTraining(ctx, deliver, remote, blobs, e)
				}()
			}(e)
		}
	}
	wg.Wait()
	for range configs {
		if err := <-errs; err != nil {
			return err
		}
	}
	best, bestLoss := "", int(^uint(0)>>1)
	for _, c := range configs {
		result, err := handle.Await(ctx, c.ID)
		if err != nil {
			return err
		}
		if result.Status != "completed" || result.Result.ID != c.ID {
			return fmt.Errorf("incomplete training: %s", c.ID)
		}
		fmt.Printf("Model %s: loss=%d\n", c.ID, result.Result.Loss)
		if result.Result.Loss < bestLoss {
			best, bestLoss = c.ID, result.Result.Loss
		}
	}
	fmt.Printf("Best model: %s; loss: %d\n", best, bestLoss)
	fmt.Println("Checkpoint and evidence directory:", dir)
	return nil
}
