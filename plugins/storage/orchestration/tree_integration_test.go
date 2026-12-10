package orchestration

import . "github.com/liangyt123/stepharbor/src/orchestration"

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/internal/scenariotest"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	redisqueue "github.com/liangyt123/stepharbor/plugins/storage/redis"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/redis/go-redis/v9"
)

type treeTestQueue interface {
	queue.Store
	queue.JobInspector
}

func TestTreeCancellationIntegration(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql", "redis"} {
		t.Run(backend, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			prefix := fmt.Sprintf("tree_%d", time.Now().UnixNano())
			if backend == "redis" {
				addr := os.Getenv("STEPHARBOR_REDIS_TEST_ADDR")
				if addr == "" {
					t.Skip("requires Redis")
				}
				client := redis.NewClient(&redis.Options{Addr: addr})
				defer client.Close()
				base := redisqueue.Store{Client: client, Prefix: prefix}
				s := redisTreeTest{Redis{Base: base}}
				runTreeCases(t, ctx, base, s.ChildStore(), s, func(g Group, jobs []queue.Job) queue.Transition {
					return queue.Transition{Wait: g.Wait(), Payload: []byte("0"), Spawn: g.Spawn(jobs)}
				})
				return
			}
			tables := queue.TableNames{Jobs: prefix + "_jobs", Events: prefix + "_events", Results: prefix + "_results"}
			db := scenariotest.Open(t, backend, tables.Jobs, tables.Events, tables.Results, prefix+"_groups", prefix+"_children", prefix+"_cancellations")
			base := gormqueue.Store{DB: db, Tables: tables}
			s, err := NewSQL(base, prefix)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.EnsureTables(ctx); err != nil {
				t.Fatal(err)
			}
			runTreeCases(t, ctx, base, s.ChildStore(), s, func(g Group, jobs []queue.Job) queue.Transition {
				return queue.Transition{Wait: g.Wait(), Payload: []byte("0"), Effect: SpawnEffect(s, g, jobs)}
			})
		})
	}
}

type treeTestStore interface {
	treeIntentStore
	ScopeStore
	DecisionReader
}

func runTreeCases(t *testing.T, ctx context.Context, base treeTestQueue, child queue.Store, store treeTestStore, spawn func(Group, []queue.Job) queue.Transition) {
	t.Helper()
	t.Run("interrupted", func(t *testing.T) {
		testTreeCancellation(t, ctx, base, child, store, spawn)
	})
	t.Run("terminal-intermediate", func(t *testing.T) {
		testTerminalIntermediate(t, ctx, base, child, store, spawn)
	})
	t.Run("fenced-spawn", func(t *testing.T) {
		testFencedSpawn(t, ctx, base, store, spawn)
	})
	t.Run("identity", func(t *testing.T) {
		testTreeIdentity(t, ctx, base, store)
	})
	t.Run("concurrent-spawn", func(t *testing.T) {
		testConcurrentSpawn(t, ctx, base, child, store, spawn)
	})
	t.Run("concurrent-completion", func(t *testing.T) {
		testConcurrentCompletion(t, ctx, base, child, store, spawn)
	})
	t.Run("concurrent-cancellation", func(t *testing.T) {
		testConcurrentCancellation(t, ctx, base, child, store, spawn)
	})
}

func testTreeCancellation(t *testing.T, ctx context.Context, base treeTestQueue, child queue.Store, store treeTestStore, spawn func(Group, []queue.Job) queue.Transition) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	job := func(id, kind string) queue.Job {
		return queue.Job{ID: id, Kind: kind, Version: "1", Subject: "tree", Payload: []byte("0"), ReadyAt: time.Now().Add(-time.Second)}
	}
	claim := func(kind string) queue.Job {
		t.Helper()
		rows, err := base.Claim(ctx, kind, "1", 1, time.Minute)
		must(err)
		if len(rows) != 1 {
			t.Fatalf("missing %s: %v", kind, rows)
		}
		return rows[0]
	}
	must(base.Transact(ctx, func(tx queue.Transaction) error {
		return base.Enqueue(ctx, tx, job("root", "root"))
	}))
	root := claim("root")
	g1 := NewGroup(root.ID, 0, 0, time.Now().Add(time.Minute))
	must(base.Apply(ctx, root, spawn(g1, []queue.Job{job(g1.ChildID(0), "branch"), job(g1.ChildID(1), "success")})))
	branch := claim("branch")
	success := claim("success")
	must(child.Apply(ctx, success, queue.Transition{Complete: true, Result: []byte("7")}))
	g2 := NewGroup(branch.ID, 0, 0, time.Now().Add(time.Minute))
	must(child.Apply(ctx, branch, spawn(g2, []queue.Job{job(g2.ChildID(0), "nested")})))
	nested := claim("nested")
	g3 := NewGroup(nested.ID, 0, 0, time.Now().Add(time.Minute))
	must(child.Apply(ctx, nested, spawn(g3, []queue.Job{job(g3.ChildID(0), "leaf")})))
	leaf := claim("leaf")

	// Simulate an interruption after the durable intent and one group commit.
	intent, err := store.beginTreeCancellation(ctx, root.ID, root.Kind, root.Version, "operator")
	must(err)
	if intent.Finished {
		t.Fatal("premature completion")
	}
	_, err = store.Cancel(ctx, g1, intent.Reason)
	must(err)
	// A new recovery loop must finish the remaining descendants.
	recoveryCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		recoverTrees(recoveryCtx, store, nil)
	}()
	defer func() { stop(); <-done }()
	for {
		rows, err := store.pendingTreeCancellations(ctx, "")
		must(err)
		if len(rows) == 0 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	for _, id := range []string{root.ID, branch.ID, nested.ID, leaf.ID} {
		status, err := base.InspectJob(ctx, id)
		must(err)
		if status.State != queue.JobCancelled || status.LastError != "operator" {
			t.Fatalf("unexpected status: %+v", status)
		}
	}
	status, err := base.InspectJob(ctx, success.ID)
	must(err)
	if status.State != queue.JobDone {
		t.Fatal(status)
	}
	if err := child.Apply(ctx, leaf, queue.Transition{Complete: true}); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatalf("stale leaf lease: %v", err)
	}
	must(cancelTree(ctx, store, root.ID, root.Kind, root.Version, "duplicate"))
	status, err = base.InspectJob(ctx, root.ID)
	must(err)
	if status.LastError != "operator" {
		t.Fatal(status)
	}
}

func treeMust(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func treeJob(id, kind string) queue.Job {
	return queue.Job{ID: id, Kind: kind, Version: "1", Subject: "tree", Payload: []byte("0"), ReadyAt: time.Now().Add(-time.Second)}
}

func treeEnqueue(t *testing.T, ctx context.Context, base treeTestQueue, j queue.Job) {
	t.Helper()
	treeMust(t, base.Transact(ctx, func(tx queue.Transaction) error {
		return base.Enqueue(ctx, tx, j)
	}))
}

func treeClaim(t *testing.T, ctx context.Context, base treeTestQueue, kind string) queue.Job {
	t.Helper()
	rows, err := base.Claim(ctx, kind, "1", 1, time.Minute)
	treeMust(t, err)
	if len(rows) != 1 {
		t.Fatalf("missing %s: %v", kind, rows)
	}
	return rows[0]
}

// WaitAny allows the intermediate node to complete while a grandchild is
// still running. Cancelling only nonterminal intermediates loses that leaf.
func testTerminalIntermediate(t *testing.T, ctx context.Context, base treeTestQueue, child queue.Store, store treeTestStore, spawn func(Group, []queue.Job) queue.Transition) {
	treeEnqueue(t, ctx, base, treeJob("early-root", "early-root"))
	root := treeClaim(t, ctx, base, "early-root")
	g1 := NewGroup(root.ID, 0, 0, time.Now().Add(time.Minute))
	treeMust(t, base.Apply(ctx, root, spawn(g1, []queue.Job{treeJob(g1.ChildID(0), "early-branch"), treeJob(g1.ChildID(1), "early-peer")})))
	branch := treeClaim(t, ctx, base, "early-branch")
	g2 := NewGroup(branch.ID, 0, 0, time.Now().Add(time.Minute))
	g2.Policy = WaitAny
	treeMust(t, child.Apply(ctx, branch, spawn(g2, []queue.Job{treeJob(g2.ChildID(0), "early-leaf"), treeJob(g2.ChildID(1), "early-winner")})))
	leaf := treeClaim(t, ctx, base, "early-leaf")
	winner := treeClaim(t, ctx, base, "early-winner")
	treeMust(t, child.Apply(ctx, winner, queue.Transition{Complete: true, Result: []byte("winner")}))
	before, err := store.Decision(ctx, g2)
	treeMust(t, err)
	branch = treeClaim(t, ctx, base, "early-branch")
	treeMust(t, child.Apply(ctx, branch, queue.Transition{Complete: true, Result: []byte("branch")}))
	treeMust(t, cancelTree(ctx, store, root.ID, root.Kind, root.Version, "stop tree"))
	after, err := store.Decision(ctx, g2)
	treeMust(t, err)
	if !reflect.DeepEqual(before, after) || !after.Satisfied || len(after.Receipts) != 1 {
		t.Fatalf("decision changed: before=%+v after=%+v", before, after)
	}
	for _, j := range []queue.Job{branch, winner} {
		status, err := base.InspectJob(ctx, j.ID)
		treeMust(t, err)
		if status.State != queue.JobDone {
			t.Fatal(status)
		}
	}
	status, err := base.InspectJob(ctx, leaf.ID)
	treeMust(t, err)
	if status.State != queue.JobCancelled || status.LastError != "stop tree" {
		t.Fatal(status)
	}
	receipts, err := store.Results(ctx, g2)
	treeMust(t, err)
	if len(receipts) != 2 || !receipts[0].Cancelled || receipts[1].Cancelled || string(receipts[1].Payload) != "winner" {
		t.Fatal(receipts)
	}
	if err := child.Apply(ctx, leaf, queue.Transition{Complete: true, Result: []byte("late")}); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatalf("late completion: %v", err)
	}
}

// A worker with a lease acquired before cancellation cannot create a new
// group after the durable root fence has been committed.
func testFencedSpawn(t *testing.T, ctx context.Context, base treeTestQueue, store treeTestStore, spawn func(Group, []queue.Job) queue.Transition) {
	treeEnqueue(t, ctx, base, treeJob("fenced-root", "fenced-root"))
	root := treeClaim(t, ctx, base, "fenced-root")
	intent, err := store.beginTreeCancellation(ctx, root.ID, root.Kind, root.Version, "stop")
	treeMust(t, err)
	g := NewGroup(root.ID, 0, 0, time.Now().Add(time.Minute))
	j := treeJob(g.ChildID(0), "forbidden-child")
	if err := base.Apply(ctx, root, spawn(g, []queue.Job{j})); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatalf("spawn after cancellation: %v", err)
	}
	if _, err := base.InspectJob(ctx, j.ID); !errors.Is(err, queue.ErrJobNotFound) {
		t.Fatalf("unexpected child: %v", err)
	}
	rows, err := store.listTreeGroups(ctx, root.ID, "")
	treeMust(t, err)
	if len(rows) != 0 {
		t.Fatal(rows)
	}
	treeMust(t, cancelTree(ctx, store, intent.ID, root.Kind, root.Version, intent.Reason))
}

func testTreeIdentity(t *testing.T, ctx context.Context, base treeTestQueue, store treeTestStore) {
	treeEnqueue(t, ctx, base, treeJob("identity-root", "identity-root"))
	for _, args := range [][3]string{
		{"missing-root", "identity-root", "1"},
		{"identity-root", "wrong-kind", "1"},
		{"identity-root", "identity-root", "2"},
	} {
		if err := cancelTree(ctx, store, args[0], args[1], args[2], "stop"); !errors.Is(err, queue.ErrJobNotFound) {
			t.Fatalf("identity %v: %v", args, err)
		}
	}
	status, err := base.InspectJob(ctx, "identity-root")
	treeMust(t, err)
	if status.State != queue.JobReady {
		t.Fatal(status)
	}
	root := treeClaim(t, ctx, base, "identity-root")
	treeMust(t, base.Apply(ctx, root, queue.Transition{Complete: true, Result: []byte("done")}))
	if err := cancelTree(ctx, store, root.ID, root.Kind, root.Version, "stop"); !errors.Is(err, queue.ErrJobNotActive) {
		t.Fatalf("completed root: %v", err)
	}
}

// Run both operations behind the same barrier. The winner is deliberately
// unspecified; either serial order must leave a consistent durable state.
func raceTreeOperations(first, second func() error) (error, error) {
	start := make(chan struct{})
	a, b := make(chan error, 1), make(chan error, 1)
	go func() {
		<-start
		a <- first()
	}()
	go func() {
		<-start
		b <- second()
	}()
	close(start)
	return <-a, <-b
}

func testConcurrentSpawn(t *testing.T, ctx context.Context, base treeTestQueue, child queue.Store, store treeTestStore, spawn func(Group, []queue.Job) queue.Transition) {
	t.Helper()
	for i := range 8 {
		id := fmt.Sprintf("race-spawn-%d", i)
		treeEnqueue(t, ctx, base, treeJob(id, id))
		root := treeClaim(t, ctx, base, id)
		g := NewGroup(root.ID, 0, 0, time.Now().Add(time.Minute))
		treeMust(t, base.Apply(ctx, root, spawn(g, []queue.Job{treeJob(g.ChildID(0), id+"-branch")})))
		branch := treeClaim(t, ctx, base, id+"-branch")
		nested := NewGroup(branch.ID, 0, 0, time.Now().Add(time.Minute))
		leaf := treeJob(nested.ChildID(0), id+"-leaf")
		spawnErr, cancelErr := raceTreeOperations(
			func() error { return child.Apply(ctx, branch, spawn(nested, []queue.Job{leaf})) },
			func() error { return cancelTree(ctx, store, root.ID, root.Kind, root.Version, "stop") },
		)
		treeMust(t, cancelErr)
		status, err := base.InspectJob(ctx, branch.ID)
		treeMust(t, err)
		if status.State != queue.JobCancelled {
			t.Fatal(status)
		}
		status, err = base.InspectJob(ctx, leaf.ID)
		if spawnErr == nil {
			treeMust(t, err)
			if status.State != queue.JobCancelled {
				t.Fatalf("spawned descendant escaped cancellation: %+v", status)
			}
			rows, err := store.Results(ctx, nested)
			treeMust(t, err)
			if len(rows) != 1 || !rows[0].Cancelled {
				t.Fatal(rows)
			}
		} else {
			if !errors.Is(spawnErr, queue.ErrLeaseLost) || !errors.Is(err, queue.ErrJobNotFound) {
				t.Fatalf("spawn=%v inspect=%v", spawnErr, err)
			}
			groups, err := store.listTreeGroups(ctx, branch.ID, "")
			treeMust(t, err)
			if len(groups) != 0 {
				t.Fatal(groups)
			}
		}
	}
}

func testConcurrentCompletion(t *testing.T, ctx context.Context, base treeTestQueue, child queue.Store, store treeTestStore, spawn func(Group, []queue.Job) queue.Transition) {
	t.Helper()
	for i := range 8 {
		id := fmt.Sprintf("race-complete-%d", i)
		treeEnqueue(t, ctx, base, treeJob(id, id))
		root := treeClaim(t, ctx, base, id)
		g := NewGroup(root.ID, 0, 0, time.Now().Add(time.Minute))
		treeMust(t, base.Apply(ctx, root, spawn(g, []queue.Job{treeJob(g.ChildID(0), id+"-leaf")})))
		leaf := treeClaim(t, ctx, base, id+"-leaf")
		completeErr, cancelErr := raceTreeOperations(
			func() error {
				return child.Apply(ctx, leaf, queue.Transition{Complete: true, Result: []byte("winner")})
			},
			func() error { return cancelTree(ctx, store, root.ID, root.Kind, root.Version, "stop") },
		)
		treeMust(t, cancelErr)
		rows, err := store.Results(ctx, g)
		treeMust(t, err)
		if len(rows) != 1 {
			t.Fatal(rows)
		}
		status, err := base.InspectJob(ctx, leaf.ID)
		treeMust(t, err)
		if completeErr == nil {
			if status.State != queue.JobDone || rows[0].Failed || rows[0].Cancelled || string(rows[0].Payload) != "winner" {
				t.Fatalf("committed success changed: status=%+v receipts=%+v", status, rows)
			}
		} else if !errors.Is(completeErr, queue.ErrLeaseLost) || status.State != queue.JobCancelled || !rows[0].Cancelled {
			t.Fatalf("completion=%v status=%+v receipts=%+v", completeErr, status, rows)
		}
		treeMust(t, cancelTree(ctx, store, root.ID, root.Kind, root.Version, "again"))
		after, err := store.Results(ctx, g)
		treeMust(t, err)
		if !reflect.DeepEqual(rows, after) {
			t.Fatalf("receipt changed after retry: %v -> %v", rows, after)
		}
	}
}

func testConcurrentCancellation(t *testing.T, ctx context.Context, base treeTestQueue, child queue.Store, store treeTestStore, spawn func(Group, []queue.Job) queue.Transition) {
	t.Helper()
	id := "race-cancel"
	treeEnqueue(t, ctx, base, treeJob(id, id))
	root := treeClaim(t, ctx, base, id)
	g := NewGroup(root.ID, 0, 0, time.Now().Add(time.Minute))
	treeMust(t, base.Apply(ctx, root, spawn(g, []queue.Job{treeJob(g.ChildID(0), id+"-branch")})))
	branch := treeClaim(t, ctx, base, id+"-branch")
	nested := NewGroup(branch.ID, 0, 0, time.Now().Add(time.Minute))
	treeMust(t, child.Apply(ctx, branch, spawn(nested, []queue.Job{treeJob(nested.ChildID(0), id+"-leaf")})))
	start := make(chan struct{})
	const requests = 8
	results := make(chan error, requests)
	for i := range requests {
		go func(i int) {
			<-start
			results <- cancelTree(ctx, store, root.ID, root.Kind, root.Version, fmt.Sprintf("request-%d", i))
		}(i)
	}
	close(start)
	for range requests {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	status, err := base.InspectJob(ctx, root.ID)
	treeMust(t, err)
	if status.State != queue.JobCancelled || status.LastError == "" {
		t.Fatal(status)
	}
	for _, id := range []string{branch.ID, nested.ChildID(0)} {
		got, err := base.InspectJob(ctx, id)
		treeMust(t, err)
		if got.State != queue.JobCancelled || got.LastError != status.LastError {
			t.Fatalf("inconsistent cancellation: root=%+v descendant=%+v", status, got)
		}
	}
	intent, err := store.beginTreeCancellation(ctx, root.ID, root.Kind, root.Version, "late")
	treeMust(t, err)
	if !intent.Finished || intent.Reason != status.LastError {
		t.Fatal(intent)
	}
}
