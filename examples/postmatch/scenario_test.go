package main

import operation "github.com/liangyt123/stepharbor/src/operation"

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/internal/scenariotest"
	metrics "github.com/liangyt123/stepharbor/plugins/observability/prometheus"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	"github.com/liangyt123/stepharbor/src/engine"
	"github.com/liangyt123/stepharbor/src/httpkit"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/scheduler"
	"github.com/liangyt123/stepharbor/src/worker"
)

func TestPostmatchSQLScenario(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql"} {
		t.Run(backend, func(t *testing.T) {
			persistence := scenariotest.TrackPersistence(t, "postmatch", backend)
			db := scenariotest.Open(t, backend, &post{}, &interaction{}, &personaRow{}, &memoryRow{}, "postmatch_v2_jobs", "postmatch_v2_events", "postmatch_v2_results")
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			if err := db.AutoMigrate(&post{}, &interaction{}, &personaRow{}, &memoryRow{}); err != nil {
				t.Fatal(err)
			}
			if err := seedDemo(db, 1); err != nil {
				t.Fatal(err)
			}
			// Explicit ordinal/version zero and multiple rows per composite key.
			memories := []memoryRow{
				{PersonaID: "aria", Version: 0, Ordinal: 0, Vector: "[1,0]"},
				{PersonaID: "aria", Version: 1, Ordinal: 0, Vector: "[1,0]"},
			}
			if err := db.Create(&memories).Error; err != nil {
				t.Fatal(err)
			}
			loaded, err := (sqlMemoryLoader{db: db}).GetMany(ctx, 1, []string{"aria"})
			if err != nil || len(loaded["aria"]) != 2 {
				t.Fatalf("memory version lookup: %v %v", loaded, err)
			}
			// Real SQL keyset pagination; never return the requester's persona.
			page, _, err := (sqlPeopleSource{db: db}).Page(ctx, matchQuery{OwnerID: "aria-owner"}, "a", "", 1)
			if err != nil || len(page) != 0 {
				t.Fatalf("self-match leaked: %v %v", page, err)
			}
			store := gormqueue.Store{DB: db, Tables: queue.TableNames{Jobs: "postmatch_v2_jobs", Events: "postmatch_v2_events", Results: "postmatch_v2_results"}}
			if err := store.EnsureTables(ctx); err != nil {
				t.Fatal(err)
			}
			server := httptest.NewUnstartedServer(nil)
			callbackURL := "http://" + server.Listener.Addr().String() + "/internal/moderation/callback"
			token := env("CALLBACK_TOKEN", "demo-callback-token")
			providers := newDemoProviders(callbackURL, token)
			defer providers.Close()
			app := engine.New(engine.Config{Resources: scheduler.ResourceConfig{CPUSlots: 4, NetworkSlots: 16, DatabaseSlots: 8, LiveSlots: 16}})
			client, err := app.NewJSONClient(httpkit.JSONConfig{BaseURL: providers.URL, Timeout: 5 * time.Second, MaxResponseBytes: 1 << 20})
			if err != nil {
				t.Fatal(err)
			}
			understand, err := httpkit.JSONOperation[state, understanding](client, "understand", "/understand", operation.Policy[state, understanding](5*time.Second, nil))
			if err != nil {
				t.Fatal(err)
			}
			decide, err := httpkit.JSONOperation[state, []decision](client, "decide", "/decide", operation.Policy[state, []decision](5*time.Second, nil))
			if err != nil {
				t.Fatal(err)
			}
			if err := understand.Start(ctx); err != nil {
				t.Fatal(err)
			}
			defer understand.Close()
			if err := decide.Start(ctx); err != nil {
				t.Fatal(err)
			}
			defer decide.Close()
			plan, err := buildWorkflow(sqlPeopleSource{db: db}, sqlMemoryLoader{db: db}, reviewStarter(client, callbackURL, token), 1, understand, decide)
			if err != nil {
				t.Fatal(err)
			}
			server.Config.Handler = newRouter(db, store, plan, app, map[string]*metrics.Duration{})
			server.Start()
			defer server.Close()
			w, err := plan.NewWorker(store, store, scenariotest.PersistenceVariant(t, worker.Config{Concurrency: 8, ObservePersistence: persistence, Poll: 5 * time.Millisecond, Resources: app.Resources(), OnError: func(err error) { t.Error(err) }, Scheduling: worker.SchedulingPolicy{ClaimBatch: 8}}))
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan struct{})
			go func() { defer close(done); w.Run(ctx) }()
			defer func() { cancel(); <-done }()
			n := scenariotest.Size(12, 120)
			ids := make([]string, n)
			start := time.Now()
			var wg sync.WaitGroup
			sem := make(chan struct{}, 8)
			for i := 0; i < n; i++ {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					sem <- struct{}{}
					defer func() { <-sem }()
					text := "I am learning Go"
					if i%3 == 0 {
						text = "[reject]"
					}
					for j := 0; j < 2; j++ {
						req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+"/v1/posts", strings.NewReader(fmt.Sprintf(`{"text":%q}`, text)))
						if err != nil {
							t.Error(err)
							return
						}
						req.Header.Set("Authorization", "Bearer demo-user")
						req.Header.Set("Idempotency-Key", fmt.Sprintf("post-%d", i))
						req.Header.Set("Content-Type", "application/json")
						response, err := server.Client().Do(req)
						if err != nil {
							t.Error(err)
							return
						}
						var body struct{ ID string }
						err = json.NewDecoder(response.Body).Decode(&body)
						response.Body.Close()
						if response.StatusCode != 202 || err != nil || body.ID == "" {
							t.Errorf("post %d status=%d err=%v body=%+v", i, response.StatusCode, err, body)
							return
						}
						if j == 0 {
							ids[i] = body.ID
						} else if ids[i] != body.ID {
							t.Errorf("duplicate request returned a different job")
						}
					}
				}(i)
			}
			wg.Wait()
			for {
				var count int64
				if err := db.Model(&post{}).Where("status IN ?", []string{"completed", "rejected"}).Count(&count).Error; err != nil {
					t.Fatal(err)
				}
				if count == int64(n) {
					break
				}
				select {
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				case <-time.After(10 * time.Millisecond):
				}
			}
			elapsed := time.Since(start)
			var posts, interactions, jobs int64
			for _, entry := range []struct {
				table string
				count *int64
			}{
				{"posts", &posts}, {"interactions", &interactions}, {store.Tables.Jobs, &jobs},
			} {
				if err := db.Table(entry.table).Count(entry.count).Error; err != nil {
					t.Fatal(err)
				}
			}
			if posts != int64(n) || jobs != int64(n) || interactions != int64(2*(n-n/3)) {
				t.Fatalf("posts=%d jobs=%d interactions=%d", posts, jobs, interactions)
			}
			for i, id := range ids {
				out, err := plan.AwaitResult(ctx, store, id, 10*time.Millisecond)
				want := "completed"
				if i%3 == 0 {
					want = "rejected"
				}
				if err != nil || out["status"] != want {
					t.Fatalf("post %s result=%+v expected %s error=%v", id, out, want, err)
				}
				var p post
				if err := db.First(&p, "id = ?", id).Error; err != nil || p.Status != want {
					t.Fatalf("post status=%s err=%v", p.Status, err)
				}
				var rows []interaction
				if err := db.Where("post_id = ?", id).Order("persona_id").Find(&rows).Error; err != nil {
					t.Fatal(err)
				}
				if want == "rejected" {
					if len(rows) != 0 {
						t.Fatalf("rejected post %s has interactions: %v", id, rows)
					}
				} else {
					// UnitCosine maps orthogonal vectors to .5. With the
					// matching topic and memory score, Sam scores .625 and
					// Aria scores 1; both exceed the .5 threshold.
					if len(rows) != 2 || rows[0].PersonaID != "aria" || rows[1].PersonaID != "sam" || rows[0].Action != "like" || rows[1].Action != "like" {
						t.Fatalf("unexpected interactions for %s: %+v", id, rows)
					}
				}
			}
			t.Logf("SCENARIO_REPORT scenario=postmatch backend=%s jobs=%d elapsed=%s jobs_per_second=%.2f", backend, n, elapsed, float64(n)/elapsed.Seconds())
		})
	}
}
