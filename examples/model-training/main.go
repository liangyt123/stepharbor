package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"stepharbor/examples/internal/demoruntime"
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
	runtime, closeDB, err := demoruntime.Open(ctx, dir)
	if err != nil {
		return err
	}
	defer closeDB()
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
	w, err := p.NewWorker(runtime.Base, runtime.Base, demoruntime.Config(2))
	if err != nil {
		return err
	}
	fmt.Println("Training: four synthetic configurations; estimated capacity 8 GiB (no real GPU)")
	for _, c := range configs {
		fmt.Printf("Submit model %s: rate=%d, estimated memory=4 GiB\n", c.ID, c.Rate)
		if err := demoruntime.Submit(ctx, runtime, p, c.ID, trainingState{Config: c, Deadline: time.Now().UTC().Add(time.Minute)}); err != nil {
			return err
		}
	}
	stop := demoruntime.Start(ctx, w)
	defer stop()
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
					return finishTraining(ctx, runtime.Base, remote, blobs, e)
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
		result, err := p.AwaitResult(ctx, runtime.Base, c.ID, 0)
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
