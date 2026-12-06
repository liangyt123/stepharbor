package stepharbor_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"stepharbor"
	"stepharbor/internal/scenariotest"
	"stepharbor/src/dag"
	"stepharbor/src/queue"
	gormqueue "stepharbor/src/queue/gorm"
	redisqueue "stepharbor/src/queue/redis"
	"stepharbor/src/recovery"
	"stepharbor/src/workflow"
)

func TestDAGBindingAllBackends(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql", "redis"} {
		t.Run(backend, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			var storage stepharbor.Storage
			switch backend {
			case "sqlite":
				storage = stepharbor.SQLite(filepath.Join(t.TempDir(), "dag.db"))
			case "redis":
				addr := os.Getenv("STEPHARBOR_REDIS_TEST_ADDR")
				if addr == "" {
					t.Skip("requires Redis")
				}
				client := redis.NewClient(&redis.Options{Addr: addr})
				defer client.Close()
				storage = stepharbor.Redis(redisqueue.Store{Client: client, Prefix: fmt.Sprintf("dag-binding-%d", time.Now().UnixNano())})
			default:
				db := scenariotest.Open(t, backend, "graph_bind_jobs", "graph_bind_events", "graph_bind_results", "graph_bind_groups", "graph_bind_children", "graph_bind_cancellations", "graph_bind_dag_runs", "graph_bind_dag_nodes", "graph_bind_dag_edges")
				storage = stepharbor.SQL(gormqueue.Store{DB: db, Tables: queue.TableNames{Jobs: "graph_bind_jobs", Events: "graph_bind_events", Results: "graph_bind_results"}}, "graph_bind")
			}
			type task = dag.Task[int, int]
			slow := make(chan struct{})
			fast := make(chan struct{}, 1)
			child, err := workflow.Flow("original-node", "1", func(s task) int { return s.Input },
				workflow.Transform("sum", func(ctx context.Context, s task) (task, error) {
					if s.ID == "b" && s.GraphID == "graph" {
						select {
						case <-slow:
						case <-ctx.Done():
							return s, ctx.Err()
						}
					}
					if s.ID == "c" && s.GraphID == "graph" {
						select {
						case fast <- struct{}{}:
						default:
						}
					}
					if s.Input < 0 {
						return s, recovery.Permanent(errors.New("negative input"))
					}
					for _, parent := range s.Parents {
						s.Input += parent.Value
					}
					return s, nil
				}))
			must(t, err)
			bind := func(app *stepharbor.App) (*stepharbor.GraphHandle[int, int], error) {
				return stepharbor.BindDAG(app, "dag-diamond", "1", dag.Limits{MaxNodes: 5, MaxParallel: 2}, child)
			}
			open := func() (*stepharbor.App, *stepharbor.GraphHandle[int, int]) {
				t.Helper()
				app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: storage, Workers: 2})
				must(t, err)
				h, err := bind(app)
				if err != nil {
					_ = app.Close()
					t.Fatal(err)
				}
				must(t, app.Start(ctx))
				return app, h
			}
			app, h := open()
			defer app.Close()
			must(t, h.Create(ctx, "graph", []dag.Node[int]{
				{ID: "a", Input: 1},
				{ID: "b", Input: 2},
				{ID: "c", Input: 3, DependsOn: []string{"a"}},
			}))
			select {
			case <-fast:
			case <-ctx.Done():
				t.Fatal("C waited for unrelated B")
			}
			must(t, h.Append(ctx, "graph", []dag.Node[int]{{ID: "d", Input: 4, DependsOn: []string{"c", "b"}}}))
			must(t, h.Seal(ctx, "graph"))
			close(slow)
			got, err := h.Await(ctx, "graph")
			must(t, err)
			if !got.Done() || len(got.Nodes) != 4 || got.Values["d"] != 10 {
				t.Fatalf("result=%+v", got)
			}
			if err := h.Submit(ctx, "graph", []dag.Node[int]{{ID: "a"}}); err == nil {
				t.Fatal("duplicate graph accepted")
			}
			must(t, app.Close())
			app, h = open()
			defer app.Close()
			got, err = h.Await(ctx, "graph")
			must(t, err)
			if !got.Done() || got.Values["d"] != 10 {
				t.Fatalf("restored=%+v", got)
			}

			got, err = h.Run(ctx, "failure", []dag.Node[int]{
				{ID: "a", Input: -1},
				{ID: "b", Input: 2},
				{ID: "c", DependsOn: []string{"a", "b"}},
				{ID: "d", DependsOn: []string{"c"}},
				{ID: "e", Input: 5, DependsOn: []string{"b"}},
			})
			must(t, err)
			if !got.Done() || got.Nodes[0].Status != dag.Failed || got.Nodes[2].Status != dag.Blocked || got.Nodes[3].Status != dag.Blocked || got.Values["e"] != 7 {
				t.Fatalf("failure=%+v", got)
			}
		})
	}
}
