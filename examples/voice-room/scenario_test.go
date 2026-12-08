package main

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/internal/scenariotest"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/worker"
)

func TestVoiceRoomSQLScenario(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql"} {
		t.Run(backend, func(t *testing.T) {
			persistence := scenariotest.TrackPersistence(t, "voice-room", backend)
			db := scenariotest.Open(t, backend, &room{}, &speaker{}, &session{}, &award{}, "workflow_jobs", "workflow_events", "workflow_results")
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			a := &application{db: db, store: gormqueue.Store{DB: db, Wakeup: &queue.Wakeup{}}, joinTimeout: 45 * time.Second}
			if err := a.setup(ctx); err != nil {
				t.Fatal(err)
			}
			n := scenariotest.Size(12, 120)
			for i := 0; i < n; i++ {
				l1, l2 := fmt.Sprintf("a%d", i), fmt.Sprintf("b%d", i)
				r := room{ID: fmt.Sprintf("r%d", i), Language: l2, Capacity: 2}
				people := []speaker{
					{ID: fmt.Sprintf("first%d", i), Language: l1, Wants: l2, WaitingSince: time.Now()},
					{ID: fmt.Sprintf("peer%d", i), Language: l2, Wants: l1, WaitingSince: time.Now()},
				}
				if err := db.Create(&r).Error; err != nil {
					t.Fatal(err)
				}
				if err := db.Create(&people).Error; err != nil {
					t.Fatal(err)
				}
			}
			var mu sync.Mutex
			var failures []error
			w, err := a.plan.NewWorker(a.store, a.store, scenariotest.PersistenceVariant(t, worker.Config{Concurrency: 8, ObservePersistence: persistence, Poll: 5 * time.Millisecond, OnError: func(err error) { mu.Lock(); failures = append(failures, err); mu.Unlock() }}))
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan struct{})
			go func() { defer close(done); w.Run(ctx) }()
			defer func() { cancel(); <-done }()
			began := time.Now()
			var wg sync.WaitGroup
			sem := make(chan struct{}, 8)
			for i := 0; i < n; i++ {
				sem <- struct{}{}
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					defer func() { <-sem }()
					id := fmt.Sprintf("session%d", i)
					s, err := a.start(ctx, startRequest{ID: id, Room: fmt.Sprintf("r%d", i), Speaker: fmt.Sprintf("first%d", i)})
					if err != nil {
						t.Errorf("start %s: %v", id, err)
						return
					}
					// Both actors race to join; duplicated callbacks and leaves
					// must not lose a flag or award points twice.
					var joins sync.WaitGroup
					for _, actor := range []string{s.Requester, s.Partner, s.Requester, s.Partner} {
						joins.Add(1)
						go func(actor string) {
							defer joins.Done()
							if err := a.join(ctx, id, actor); err != nil {
								t.Errorf("join %s: %v", id, err)
							}
						}(actor)
					}
					joins.Wait()
					status, err := a.plan.AwaitResult(ctx, a.store, id, 500*time.Millisecond)
					if err != nil || status != active {
						t.Errorf("session %s result %s err=%v", id, status, err)
						return
					}
					var leaves sync.WaitGroup
					for _, actor := range []string{s.Requester, s.Partner} {
						leaves.Add(1)
						go func(actor string) {
							defer leaves.Done()
							if err := a.leave(ctx, id, actor); err != nil {
								t.Errorf("leave %s: %v", id, err)
							}
						}(actor)
					}
					leaves.Wait()
				}(i)
			}
			wg.Wait()
			elapsed := time.Since(began)
			var count int64
			if err := db.Model(&session{}).Where("status = ? AND joined_first = ? AND joined_peer = ?", closed, true, true).Count(&count).Error; err != nil || count != int64(n) {
				t.Errorf("closed sessions=%d err=%v", count, err)
			}
			if err := db.Model(&award{}).Where("points = ?", 10).Count(&count).Error; err != nil || count != int64(2*n) {
				t.Errorf("awards=%d err=%v", count, err)
			}
			if err := db.Model(&room{}).Where("used <> ?", 0).Count(&count).Error; err != nil || count != 0 {
				t.Errorf("leaked seats=%d err=%v", count, err)
			}
			if err := db.Model(&speaker{}).Where("session_id <> ?", "").Count(&count).Error; err != nil || count != 0 {
				t.Errorf("leaked speakers=%d err=%v", count, err)
			}
			mu.Lock()
			defer mu.Unlock()
			if len(failures) != 0 {
				t.Errorf("worker errors: %v", failures)
			}
			t.Logf("SCENARIO_REPORT scenario=voice-room backend=%s sessions=%d elapsed=%s sessions_per_second=%.2f", backend, n, elapsed, float64(n)/elapsed.Seconds())
		})
	}
}

var _ queue.Store = gormqueue.Store{}
