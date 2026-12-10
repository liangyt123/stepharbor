package redis

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/src/dag/model"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/redis/go-redis/v9"
)

func awaitTestGraph(t *testing.T) (*GraphStore, context.Context) {
	t.Helper()
	addr := os.Getenv("STEPHARBOR_REDIS_TEST_ADDR")
	if addr == "" {
		t.Skip("requires Redis")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	client := redis.NewClient(&redis.Options{Addr: addr})
	t.Cleanup(func() { _ = client.Close() })
	base := Store{Client: client, Prefix: fmt.Sprintf("dag-await-%d", time.Now().UnixNano())}
	graph, err := NewGraphStore(base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		iter := client.Scan(ctx, 0, base.root()+":*", 100).Iterator()
		var keys []string
		for iter.Next(ctx) {
			keys = append(keys, iter.Val())
		}
		if err := iter.Err(); err != nil {
			t.Error(err)
		}
		if len(keys) > 0 {
			if err := client.Unlink(ctx, keys...).Err(); err != nil {
				t.Error(err)
			}
		}
	})
	return graph, ctx
}

func createAwaitTestGraph(t *testing.T, ctx context.Context, graph *GraphStore, sealed bool, chain bool) {
	t.Helper()
	makeNode := func(name string, parents ...string) model.NodeSpec {
		return model.NodeSpec{ID: name, Parents: parents, Job: queue.Job{
			ID: model.JobID("run", name), Kind: "await.step", Version: "1",
			Subject: "a-different-job-subject", Payload: []byte("state"), ReadyAt: time.Now(),
		}}
	}
	nodes := []model.NodeSpec{makeNode("first")}
	if chain {
		nodes = append(nodes, makeNode("second", "first"))
	}
	spec := model.GraphSpec{ID: "run", MaxNodes: 2, MaxParallel: 1, Sealed: sealed}
	if err := graph.Create(ctx, spec, nodes); err != nil {
		t.Fatal(err)
	}
}

func claimAwaitTestJob(t *testing.T, ctx context.Context, store queue.Store) queue.Job {
	t.Helper()
	jobs, err := store.Claim(ctx, "await.step", "1", 1, time.Minute)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("claim returned %d jobs: %v", len(jobs), err)
	}
	return jobs[0]
}

func checkGraphHint(t *testing.T, signal <-chan struct{}, want bool) {
	t.Helper()
	select {
	case <-signal:
		if !want {
			t.Fatal("unexpected graph completion hint")
		}
	default:
		if want {
			t.Fatal("missing graph completion hint")
		}
	}
}

func TestDAGAwaitNotifiesAfterTerminalCommit(t *testing.T) {
	for _, scenario := range []string{"success", "seal", "seal-active", "fail", "cancel"} {
		t.Run(scenario, func(t *testing.T) {
			graph, ctx := awaitTestGraph(t)
			open := scenario == "seal" || scenario == "seal-active"
			createAwaitTestGraph(t, ctx, graph, !open, !open)
			first, releaseFirst := graph.results.SubscribeResult("run")
			defer releaseFirst()
			second, releaseSecond := graph.results.SubscribeResult("run")
			defer releaseSecond()
			store := graph.WorkerStore()
			job := claimAwaitTestJob(t, ctx, store)
			complete := queue.Transition{Complete: true, Result: []byte("ok")}
			var expected model.Status
			var err error
			switch scenario {
			case "success":
				if err := store.Apply(ctx, job, complete); err != nil {
					t.Fatal(err)
				}
				checkGraphHint(t, first, false)
				if err := store.Apply(ctx, job, complete); !errors.Is(err, queue.ErrLeaseLost) {
					t.Fatalf("stale apply: %v", err)
				}
				checkGraphHint(t, second, false)
				err = store.Apply(ctx, claimAwaitTestJob(t, ctx, store), complete)
				expected = model.Succeeded
			case "seal":
				if err := store.Apply(ctx, job, complete); err != nil {
					t.Fatal(err)
				}
				checkGraphHint(t, first, false)
				err = graph.Seal(ctx, "run")
				expected = model.Succeeded
			case "seal-active":
				if err := graph.Seal(ctx, "run"); err != nil {
					t.Fatal(err)
				}
				checkGraphHint(t, first, false)
				err = store.Apply(ctx, job, complete)
				expected = model.Succeeded
			case "fail":
				err = store.Fail(ctx, job, errors.New("test failure"))
				expected = model.Blocked
			case "cancel":
				err = graph.Cancel(ctx, "run", "test cancellation")
				expected = model.Cancelled
			}
			if err != nil {
				t.Fatal(err)
			}
			checkGraphHint(t, first, true)
			checkGraphHint(t, second, true)
			snapshot, err := graph.AwaitGraph(ctx, "run")
			if err != nil || !snapshot.Done() || snapshot.Nodes[len(snapshot.Nodes)-1].Status != expected {
				t.Fatalf("terminal snapshot = %+v, err = %v", snapshot, err)
			}
			if scenario == "cancel" {
				if err := store.Apply(ctx, job, complete); !errors.Is(err, queue.ErrLeaseLost) {
					t.Fatalf("late apply after cancellation: %v", err)
				}
			}
		})
	}
}

type awaitProbe struct {
	first chan struct{}
	once  sync.Once
}

func (*awaitProbe) DialHook(next redis.DialHook) redis.DialHook { return next }
func (*awaitProbe) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}
func (h *awaitProbe) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		err := next(ctx, cmd)
		args := cmd.Args()
		if err == nil && len(args) > 4 && args[4] == "dag_snapshot_if_done" {
			h.once.Do(func() { close(h.first) })
		}
		return err
	}
}

func TestDAGAwaitPollsCompletionFromAnotherStore(t *testing.T) {
	writer, ctx := awaitTestGraph(t)
	createAwaitTestGraph(t, ctx, writer, true, false)
	client := redis.NewClient(&redis.Options{Addr: writer.base.Client.Options().Addr})
	defer client.Close()
	probe := &awaitProbe{first: make(chan struct{})}
	client.AddHook(probe)
	reader, err := NewGraphStore(Store{Client: client, Prefix: writer.base.Prefix})
	if err != nil {
		t.Fatal(err)
	}
	store := writer.WorkerStore()
	job := claimAwaitTestJob(t, ctx, store)
	result := make(chan error, 1)
	go func() {
		snapshot, err := reader.AwaitGraph(ctx, "run")
		if err == nil && !snapshot.Done() {
			err = errors.New("remote graph was not terminal")
		}
		result <- err
	}()
	select {
	case <-probe.first:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := store.Apply(ctx, job, queue.Transition{Complete: true, Result: []byte("ok")}); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}
