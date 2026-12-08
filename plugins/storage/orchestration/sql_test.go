package orchestration

import . "github.com/liangyt123/stepharbor/src/orchestration"

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/internal/scenariotest"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	"github.com/liangyt123/stepharbor/src/queue"
)

func TestAtomicSpawnAndTerminalJoin(t *testing.T) {
	db := scenariotest.Open(t, "sqlite")
	base := gormqueue.Store{DB: db}
	s, err := NewSQL(base, "test_join")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.EnsureTables(ctx))
	must(base.Transact(ctx, func(tx queue.Transaction) error {
		return base.Enqueue(ctx, tx, queue.Job{ID: "parent", Kind: "parent", Version: "1", Subject: "test", Payload: []byte("0"), ReadyAt: time.Now()})
	}))
	p, err := base.Claim(ctx, "parent", "1", 1, time.Minute)
	must(err)
	if len(p) != 1 {
		t.Fatal("parent not claimed")
	}
	g := NewGroup("parent", 0, 0, time.Now().Add(time.Minute))
	jobs := []queue.Job{{ID: g.ChildID(0), Kind: "child", Version: "1", Subject: "test", Payload: []byte("0"), ReadyAt: time.Now()}, {ID: g.ChildID(1), Kind: "child", Version: "1", Subject: "test", Payload: []byte("1"), ReadyAt: time.Now()}}
	change := queue.Transition{Wait: g.Wait(), Payload: []byte("0"), Effect: func(tx queue.Transaction) error {
		if err := s.Spawn(tx, g, jobs); err != nil {
			return err
		}
		return errors.New("rollback")
	}}
	if err := base.Apply(ctx, p[0], change); err == nil {
		t.Fatal("expected rollback")
	}
	cs, err := base.Claim(ctx, "child", "1", 2, time.Minute)
	must(err)
	if len(cs) != 0 {
		t.Fatal("rolled-back children leaked")
	}
	change.Effect = SpawnEffect(s, g, jobs)
	must(base.Apply(ctx, p[0], change))
	if err := base.Apply(ctx, p[0], change); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatal(err)
	}
	if _, err := s.Results(ctx, g); !errors.Is(err, ErrPending) {
		t.Fatal(err)
	}
	cs, err = base.Claim(ctx, "child", "1", 2, time.Minute)
	must(err)
	if len(cs) != 2 {
		t.Fatal("missing children")
	}
	child := s.ChildStore()
	must(child.Apply(ctx, cs[0], queue.Transition{Complete: true, Result: []byte("7")}))
	if err := child.Apply(ctx, cs[0], queue.Transition{Complete: true, Result: []byte("7")}); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatal(err)
	}
	if _, err := s.Results(ctx, g); !errors.Is(err, ErrPending) {
		t.Fatal(err)
	}
	must(child.Fail(ctx, cs[1], errors.New("experiment failed")))
	results, err := s.Results(ctx, g)
	must(err)
	if len(results) != 2 {
		t.Fatal(results)
	}
	failed := 0
	for _, r := range results {
		if r.Failed {
			failed++
		}
	}
	if failed != 1 {
		t.Fatal(results)
	}
	parent, err := base.Claim(ctx, "parent", "1", 1, time.Minute)
	must(err)
	if len(parent) != 1 {
		t.Fatal("parent not woken")
	}
	event, err := base.Event(ctx, "parent", g.Key(), g.Deadline)
	must(err)
	if string(event) != "all-terminal" {
		t.Fatal(string(event))
	}
}
