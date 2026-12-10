package dagsql

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"

	"github.com/liangyt123/stepharbor/internal/scenariotest"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/dag/model"
	"github.com/liangyt123/stepharbor/src/queue"
)

func TestAwaitGraphCommits(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql"} {
		t.Run(backend, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			db := scenariotest.Open(t, backend, "wake_bad_effect", "wake_jobs", "wake_events", "wake_results", "wake_dag_runs", "wake_dag_nodes", "wake_dag_edges")
			base := gormqueue.Store{DB: db, Tables: queue.TableNames{Jobs: "wake_jobs", Events: "wake_events", Results: "wake_results"}}
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			writer, err := New(base, "wake")
			must(err)
			must(writer.EnsureTables(ctx))
			reader := *writer
			if reader != *writer {
				t.Fatal("a Store copy must compare equal to the original")
			}
			worker := writer.WorkerStore()
			complete := queue.Transition{Complete: true, Result: []byte("42")}
			create := func(run string, sealed, child bool) queue.Job {
				t.Helper()
				node := func(id string, parents ...string) dag.NodeSpec {
					return dag.NodeSpec{ID: id, Parents: parents, Job: queue.Job{
						ID: model.JobID(run, id), Kind: "node", Version: "1", Subject: run, Payload: []byte("0"), ReadyAt: time.Now(),
					}}
				}
				nodes := []dag.NodeSpec{node("root")}
				if child {
					nodes = append(nodes, node("child", "root"))
				}
				must(writer.Create(ctx, dag.GraphSpec{ID: run, MaxNodes: 2, MaxParallel: 1, Sealed: sealed}, nodes))
				jobs, err := worker.Claim(ctx, "node", "1", 1, time.Minute)
				must(err)
				if len(jobs) != 1 || jobs[0].ID != nodes[0].Job.ID {
					t.Fatalf("claimed jobs: %+v", jobs)
				}
				return jobs[0]
			}
			checkHint := func(signal <-chan struct{}, want bool) {
				t.Helper()
				var got bool
				select {
				case <-signal:
					got = true
				default:
				}
				if got != want {
					t.Fatalf("graph commit hint = %v, want %v", got, want)
				}
			}

			for _, mode := range []string{"complete", "complete-then-seal", "seal-then-complete", "failure", "cancel"} {
				func() {
					t.Log(mode)
					run := "run-" + mode
					job := create(run, mode == "complete" || mode == "failure", mode == "failure")
					hint, release := reader.results.SubscribeResult(run)
					defer release()
					switch mode {
					case "complete":
						must(worker.Apply(ctx, job, complete))
					case "complete-then-seal":
						must(worker.Apply(ctx, job, complete))
						checkHint(hint, false)
						must(writer.Seal(ctx, run))
					case "seal-then-complete":
						must(writer.Seal(ctx, run))
						checkHint(hint, false)
						must(worker.Apply(ctx, job, complete))
					case "failure":
						must(worker.Fail(ctx, job, errors.New("handler failed")))
					case "cancel":
						must(writer.Cancel(ctx, run, "stop"))
						if err := worker.Apply(ctx, job, complete); !errors.Is(err, queue.ErrLeaseLost) {
							t.Fatalf("stale completion: %v", err)
						}
					}
					checkHint(hint, true)
					snapshot, err := reader.AwaitGraph(ctx, run)
					must(err)
					if !snapshot.Done() || snapshot.Terminal == 0 {
						t.Fatalf("terminal snapshot: %+v", snapshot)
					}
				}()
			}

			run := "batch-commit"
			nodes := make([]dag.NodeSpec, 0, 2)
			for _, id := range []string{"first", "second"} {
				nodes = append(nodes, dag.NodeSpec{ID: id, Job: queue.Job{
					ID: model.JobID(run, id), Kind: "node", Version: "1", Subject: run, Payload: []byte("0"), ReadyAt: time.Now(),
				}})
			}
			must(writer.Create(ctx, dag.GraphSpec{ID: run, MaxNodes: 2, MaxParallel: 2, Sealed: true}, nodes))
			jobs, err := worker.Claim(ctx, "node", "1", 2, time.Minute)
			must(err)
			if len(jobs) != 2 {
				t.Fatalf("claimed jobs: %+v", jobs)
			}
			hint, release := reader.results.SubscribeResult(run)
			defer release()
			items := []queue.ApplyItem{{Job: jobs[0], Transition: complete}, {Job: jobs[1], Transition: complete}}
			checkHint(hint, false)
			for _, err := range worker.(queue.BatchApplier).ApplyBatch(ctx, items) {
				must(err)
			}
			checkHint(hint, true)
			snapshot, err := reader.AwaitGraph(ctx, run)
			must(err)
			if !snapshot.Done() || snapshot.Terminal != 2 {
				t.Fatalf("batch terminal snapshot: %+v", snapshot)
			}

			if backend == "postgres" {
				must(db.Exec(`CREATE TABLE wake_bad_effect (parent varchar(128) REFERENCES wake_dag_runs(id) DEFERRABLE INITIALLY DEFERRED)`).Error)
				job := create("rollback", true, false)
				hint, release := writer.results.SubscribeResult(job.Subject)
				defer release()
				change := complete
				change.Effect = func(tx queue.Transaction) error {
					return tx.(*gorm.DB).Exec("INSERT INTO wake_bad_effect VALUES ('absent')").Error
				}
				var constraint *pgconn.PgError
				if err := worker.Apply(ctx, job, change); !errors.As(err, &constraint) || constraint.Code != "23503" {
					t.Fatalf("expected foreign key failure at commit: %v", err)
				}
				checkHint(hint, false)
				if _, done, err := writer.SnapshotIfDone(ctx, job.Subject); err != nil || done {
					t.Fatalf("rolled-back terminal state: done=%t err=%v", done, err)
				}
				must(worker.Apply(ctx, job, complete))
				checkHint(hint, true)
			}

			// Independent adapters have independent hint channels.
			job := create("remote", true, false)
			observer, err := New(base, "wake")
			must(err)
			probed := make(chan struct{})
			var firstProbe sync.Once
			must(db.Callback().Query().After("gorm:query").Register("test:graph_probe", func(tx *gorm.DB) {
				if tx.Statement.Table == observer.runs && len(tx.Statement.Selects) == 3 {
					firstProbe.Do(func() { close(probed) })
				}
			}))
			observed := make(chan error, 1)
			go func() {
				snapshot, err := observer.AwaitGraph(ctx, job.Subject)
				if err == nil && !snapshot.Done() {
					err = errors.New("observer returned before graph was terminal")
				}
				observed <- err
			}()
			select {
			case <-probed:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			must(worker.Apply(ctx, job, complete))
			must(<-observed)
		})
	}
}
