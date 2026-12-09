// Independent two-process SQLite upgrade contract. CI compiles this same
// consumer against the baseline module and against the candidate module.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"sync/atomic"
	"time"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/plugins/storage/sqlite"
	"github.com/liangyt123/stepharbor/src/workflow"
)

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func main() {
	if len(os.Args) != 4 || (os.Args[1] != "seed" && os.Args[1] != "resume") {
		log.Fatal("usage: consumer seed|resume DATABASE KEYFILE")
	}
	seed := os.Args[1] == "seed"
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: sqlite.Storage(os.Args[2]), RecordCodec: record.RecordOptions{}, Workers: 1})
	check(err)
	defer app.Close()
	var replayed atomic.Bool
	task, err := stepharbor.BindTask(app, "upgrade-double", "1", func(_ context.Context, n int) (int, error) {
		if !seed && n == 21 {
			replayed.Store(true)
			return 0, errors.New("completed task replayed")
		}
		return n * 2, nil
	})
	check(err)
	keys := make(chan string, 8)
	plan, err := workflow.Flow(record.RecordOptions{}, "upgrade-approval", "1", func(n int) int { return n },
		workflow.Await("approval", workflow.Async[int]{
			Timeout: 10 * time.Minute,
			Start: func(ctx context.Context, _ workflow.StepContext, _ int, key string) error {
				select {
				case keys <- key:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			},
			OnEvent: func(_ context.Context, _ workflow.StepContext, n int, payload []byte) (workflow.Outcome[int], error) {
				if string(payload) != "approved" {
					return workflow.Outcome[int]{}, errors.New("unexpected approval")
				}
				return workflow.Complete(n * 2), nil
			},
			OnTimeout: func(context.Context, workflow.StepContext, int) (workflow.Outcome[int], error) {
				return workflow.Outcome[int]{}, errors.New("approval expired")
			},
		}),
	)
	check(err)
	approval, err := stepharbor.Bind(app, plan)
	check(err)
	check(app.Start(ctx))
	if seed {
		check(task.Submit(ctx, "completed", 21))
		got, err := task.Await(ctx, "completed")
		check(err)
		if got != 42 {
			log.Fatalf("baseline completed result: %d", got)
		}
		check(approval.Submit(ctx, "pending", 21))
		var key string
		select {
		case key = <-keys:
		case <-ctx.Done():
			log.Fatal(ctx.Err())
		}
		check(app.Close())
		if key == "" {
			log.Fatal("missing approval key")
		}
		check(os.WriteFile(os.Args[3], []byte(key), 0600))
		fmt.Println("Seeded: completed and pending")
		return
	}
	key, err := os.ReadFile(os.Args[3])
	check(err)
	got, err := task.Await(ctx, "completed")
	check(err)
	if got != 42 {
		log.Fatalf("restored completed result: %d", got)
	}
	check(approval.Signal(ctx, "pending", string(key), []byte("approved")))
	got, err = approval.Await(ctx, "pending")
	check(err)
	if got != 42 {
		log.Fatalf("resumed pending result: %d", got)
	}
	check(task.Submit(ctx, "new", 22))
	got, err = task.Await(ctx, "new")
	check(err)
	if got != 44 {
		log.Fatalf("new task result: %d", got)
	}
	check(app.Close())
	if replayed.Load() {
		log.Fatal("completed task replayed")
	}
	fmt.Println("Upgrade: completed=42 pending=42 new=44")
}
