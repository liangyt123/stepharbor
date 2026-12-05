package scheduler

import (
	"context"
	"sync"
	"time"
)

// ClaimedLoop describes one source of already-reserved work. Claim must
// transfer one live permit per item and return no items on error.
type ClaimedLoop[T any] struct {
	Claim          func(context.Context) ([]T, error)
	RetryDelay     func(error) time.Duration
	Prepare        func(T) bool
	PrepareContext func(context.Context, T) bool
	Cleanup        func(context.Context, T)
	Execute        func(context.Context, T)
}

// RunClaimedTasks owns the lifetime of claim loops and their accepted jobs.
// Background tasks and claim loops are joined before waiting for all jobs.
func RunClaimedTasks[T any](ctx context.Context, resources *Resources, copies int, factory func() ClaimedLoop[T], tasks ...Task) {
	var jobs sync.WaitGroup
	if copies > 0 {
		tasks = append(tasks, Task{Copies: copies, Run: func(ctx context.Context) {
			runClaimed(ctx, &jobs, resources, factory())
		}})
	}
	RunTasks(ctx, tasks...)
	jobs.Wait()
}

func runClaimed[T any](ctx context.Context, jobs *sync.WaitGroup, resources *Resources, loop ClaimedLoop[T]) {
	for ctx.Err() == nil {
		items, err := loop.Claim(ctx)
		if err != nil {
			timer := time.NewTimer(loop.RetryDelay(err))
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			continue
		}
		for _, item := range items {
			prepared := true
			if loop.PrepareContext != nil {
				prepared = loop.PrepareContext(ctx, item)
			} else if loop.Prepare != nil {
				prepared = loop.Prepare(item)
			}
			if !prepared {
				resources.Release()
				continue
			}
			jobs.Add(1)
			go func(item T) {
				defer jobs.Done()
				if loop.Cleanup != nil {
					defer loop.Cleanup(ctx, item)
				}
				resources.RunReserved(ctx, func(scoped context.Context) {
					loop.Execute(scoped, item)
				})
			}(item)
		}
	}
}
