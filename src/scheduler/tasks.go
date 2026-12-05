package scheduler

import (
	"context"
	"sync"
	"time"
)

// Task declares a background callback. Copies defaults to one. Each callback
// must return when its context is canceled.
type Task struct {
	Run      func(context.Context)
	Disabled bool
	Copies   int
}

// RunTasks starts enabled callbacks and waits for them to exit.
func RunTasks(ctx context.Context, tasks ...Task) {
	var group sync.WaitGroup
	for _, task := range tasks {
		if task.Disabled {
			continue
		}
		copies := task.Copies
		if copies == 0 {
			copies = 1
		}
		for i := 0; i < copies; i++ {
			group.Add(1)
			go func(run func(context.Context)) {
				defer group.Done()
				run(ctx)
			}(task.Run)
		}
	}
	group.Wait()
}

// Poll waits for interval before each serial execution of run. Each execution
// gets a fresh timeout derived from ctx. The callback must honor cancellation.
func Poll(ctx context.Context, interval, timeout time.Duration, run func(context.Context)) {
	timer := time.NewTimer(interval)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			if ctx.Err() != nil {
				return
			}
		}

		operation, cancel := context.WithTimeout(ctx, timeout)
		run(operation)
		cancel()
		timer.Reset(interval)
	}
}

// Periodic declares a serial periodic callback with a fixed delay after
// each completion. The callback must return; cancellation stops future runs.
func Periodic(interval time.Duration, run func()) Task {
	return Task{Run: func(ctx context.Context) {
		timer := time.NewTimer(interval)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				if ctx.Err() != nil {
					return
				}
				run()
				timer.Reset(interval)
			}
		}
	}}
}

// ParallelEach calls run once per item, with at most limit callbacks active.
// A limit below one is treated as one. Callbacks receive ctx and decide how
// to handle cancellation. The function waits for every callback to return.
func ParallelEach[T any](ctx context.Context, items []T, limit int, run func(context.Context, T)) {
	workers := minInt(len(items), maxInt(limit, 1))
	switch workers {
	case 0:
		return
	case 1:
		for _, item := range items {
			run(ctx, item)
		}
		return
	}

	var group sync.WaitGroup
	group.Add(workers)
	for index := 0; index < workers; index++ {
		go func(index int) {
			defer group.Done()
			for i := index; i < len(items); i += workers {
				run(ctx, items[i])
			}
		}(index)
	}
	group.Wait()
}
