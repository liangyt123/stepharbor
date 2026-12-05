package discovery

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"stepharbor/internal/scenariotest"
	"stepharbor/src/artifact"
	"stepharbor/src/budget"
	"stepharbor/src/executor"
	"stepharbor/src/orchestration"
	"stepharbor/src/queue"
	gormqueue "stepharbor/src/queue/gorm"
	redisqueue "stepharbor/src/queue/redis"
	"stepharbor/src/rank"
	"stepharbor/src/search"
	"stepharbor/src/worker"
	"stepharbor/src/workflow"
)

type researchQueue interface {
	queue.Store
	queue.Events
	queue.ResultReader
}

type hypothesis struct {
	Candidate int
	Ledger    string
	Deadline  time.Time
	Output    evidence
}
type evidence struct {
	Candidate, Score int
	Artifact         artifact.Ref
}
type investigation struct {
	Ledger   string
	Deadline time.Time
	Stage    int
	Best     evidence
	Verified bool
	Failed   int
	History  []artifact.Ref
}

func researchStrategy() search.Strategy[investigation, hypothesis, evidence] {
	return search.Strategy[investigation, hypothesis, evidence]{
		Generate: func(_ context.Context, s investigation, limit int) ([]hypothesis, error) {
			var candidates []int
			switch s.Stage {
			case 0:
				candidates = []int{0, 4, 8, 12, 16}
			case 1:
				candidates = []int{s.Best.Candidate - 2, s.Best.Candidate + 2}
			case 2:
				candidates = []int{s.Best.Candidate - 1, s.Best.Candidate + 1}
			case 3:
				candidates = []int{s.Best.Candidate} // independent execution ID
			default:
				return nil, nil
			}
			out := make([]hypothesis, 0, min(limit, len(candidates)))
			for _, n := range candidates {
				if n >= 0 && len(out) < limit {
					out = append(out, hypothesis{Candidate: n, Ledger: s.Ledger, Deadline: s.Deadline})
				}
			}
			return out, nil
		},
		Update: func(_ context.Context, s investigation, results []search.Evaluation[hypothesis, evidence]) (investigation, error) {
			candidates := make([]evidence, 0, len(results)+1)
			for _, r := range results {
				if r.Failed || r.Cancelled {
					s.Failed++
					continue
				}
				if r.Value.Candidate != r.Candidate.Candidate {
					return s, errors.New("wrong experiment identity")
				}
				candidates = append(candidates, r.Value)
				s.History = append(s.History, r.Value.Artifact)
			}
			if len(candidates) == 0 {
				return s, errors.New("no successful experiments")
			}
			if s.Stage == 3 {
				s.Verified = candidates[0].Candidate == s.Best.Candidate && candidates[0].Score == s.Best.Score
			} else {
				if s.Stage > 0 {
					candidates = append(candidates, s.Best)
				}
				s.Best = rank.TopK(candidates, 1, func(a, b evidence) bool {
					if a.Score == b.Score {
						return a.Candidate < b.Candidate
					}
					return a.Score < b.Score
				})[0]
			}
			s.Stage++
			return s, nil
		},
		Stop: func(s investigation) bool { return s.Verified },
	}
}

// External execution identity is stable across queue lease retries. The
// ledger closes only after a confirmed terminal status. A replay of a
// settled receipt uses Inspect, never launches work again.
func researchChild(ledger budget.Store, exec executor.Executor, blobs artifact.Store) (*workflow.Plan[hypothesis, evidence], error) {
	return workflow.Build(workflow.Spec[hypothesis, evidence]{
		Name: "research-evaluation", Version: "1", Start: "execute", Result: func(s hypothesis) evidence { return s.Output },
		Steps: map[string]workflow.Step[hypothesis]{"execute": {Run: func(ctx context.Context, info workflow.StepContext, s hypothesis) (workflow.Outcome[hypothesis], error) {
			var zero workflow.Outcome[hypothesis]
			id := fmt.Sprintf("%x", sha256.Sum256([]byte(info.JobID)))
			units := budget.Units{Experiments: 1}
			reservation, err := ledger.Reserve(ctx, s.Ledger, id, units)
			if err != nil {
				return zero, err
			}
			var status executor.Status
			switch reservation.State {
			case budget.Reserved:
				status, err = exec.Submit(ctx, executor.Spec{ID: id, Kind: "quadratic", Parameter: strconv.Itoa(s.Candidate), Deadline: s.Deadline})
			case budget.Settled:
				status, err = exec.Inspect(ctx, id)
			default:
				return zero, budget.ErrClosed
			}
			if err != nil {
				return zero, err
			} // Unknown execution: retain held units.
			if !status.State.Terminal() {
				return zero, errors.New("fixture execution is not terminal")
			}
			// A terminal attempted execution consumes one experiment even if failed.
			if _, err := ledger.Settle(ctx, s.Ledger, id, units); err != nil {
				return zero, err
			}
			if status.State != executor.Succeeded || len(status.Output) != 1 {
				return zero, fmt.Errorf("experiment %s", status.State)
			}
			reader, err := blobs.Open(ctx, status.Output[0])
			if err != nil {
				return zero, err
			}
			var report experimentReport
			err = json.NewDecoder(reader).Decode(&report)
			reader.Close()
			if err != nil {
				return zero, err
			}
			if report.Candidate != s.Candidate {
				return zero, errors.New("artifact candidate mismatch")
			}
			s.Output = evidence{report.Candidate, report.Score, status.Output[0]}
			return workflow.Complete(s), nil
		}}},
	})
}

func runResearch(t *testing.T, ctx context.Context, backend string, base researchQueue, join search.JoinBackend, childStore queue.Store, ledger budget.Store, exec executor.Executor, blobs artifact.Store, execCount func() int64) {
	t.Helper()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	const id = "research"
	const count = 10 // five coarse, two refine, two fine, one reproduction
	must(ledger.Create(ctx, id, budget.Units{Experiments: count}))
	build := func() (*workflow.Plan[search.State[investigation, hypothesis], search.State[investigation, hypothesis]], *workflow.Plan[hypothesis, evidence]) {
		t.Helper()
		child, err := researchChild(ledger, exec, blobs)
		must(err)
		parent, err := search.Build("multiround", "1", search.Limits{MaxRounds: 4, MaxPerRound: 5, MaxCandidates: count, RoundTimeout: time.Minute}, researchStrategy(), child, join)
		must(err)
		return parent, child
	}
	parent, child := build()
	state := search.State[investigation, hypothesis]{Data: investigation{Ledger: id, Deadline: time.Now().UTC().Add(2 * time.Minute)}}
	must(base.Transact(ctx, func(tx queue.Transaction) error {
		return parent.Enqueue(ctx, base, tx, id, "science", state, time.Now())
	}))
	jobs, err := base.Claim(ctx, "multiround.*", "1", 1, time.Minute)
	must(err)
	if len(jobs) != 1 {
		t.Fatal(jobs)
	}
	handler, err := parent.Handler(base)
	must(err)
	change, err := handler(ctx, jobs[0])
	must(err)
	start := time.Now()
	must(base.Apply(ctx, jobs[0], change))
	if err := base.Apply(ctx, jobs[0], change); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatal("duplicate spawn", err)
	}
	// Simulate crash after remote execution and budget settlement but before
	// the child completion commit: run the same leased handler again.
	jobs, err = childStore.Claim(ctx, "research-evaluation.*", "1", 1, time.Minute)
	must(err)
	if len(jobs) != 1 {
		t.Fatal(jobs)
	}
	ch, err := child.Handler(base)
	must(err)
	first, err := ch(ctx, jobs[0])
	must(err)
	parent, child = build() // recreate typed plans, no in-memory progress required
	ch, err = child.Handler(base)
	must(err)
	replay, err := ch(ctx, jobs[0])
	must(err)
	if string(first.Result) != string(replay.Result) {
		t.Fatal("replayed result changed")
	}
	must(childStore.Apply(ctx, jobs[0], replay))
	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	pw, err := parent.NewWorker(base, base, worker.Config{Concurrency: 2, Poll: 5 * time.Millisecond, OnError: func(e error) { t.Error(e) }})
	must(err)
	cw, err := child.NewWorker(childStore, base, worker.Config{Concurrency: 12, Poll: 5 * time.Millisecond, OnError: func(e error) { t.Error(e) }})
	must(err)
	pd, cd := make(chan struct{}), make(chan struct{})
	go func() { defer close(pd); pw.Run(runCtx) }()
	go func() { defer close(cd); cw.Run(runCtx) }()
	defer func() { stop(); <-pd; <-cd }()
	var result search.State[investigation, hypothesis]
	for {
		result, err = parent.LoadResult(ctx, base, id)
		if err == nil {
			break
		}
		if !errors.Is(err, queue.ErrResultPending) {
			t.Fatal(err)
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	if result.Status != search.Converged || result.Round != 4 || result.Issued != count || result.Data.Best.Candidate != 7 || result.Data.Best.Score != 0 || !result.Data.Verified || result.Data.Failed != 0 || len(result.Data.History) != count {
		t.Fatalf("unexpected investigation: %+v", result)
	}
	snap, err := ledger.Snapshot(ctx, id)
	must(err)
	if snap.Held != (budget.Units{}) || snap.Spent.Experiments != count || execCount() != count {
		t.Fatalf("execution/budget mismatch: %+v count=%d", snap, execCount())
	}
	if _, err := ledger.Reserve(ctx, id, "extra", budget.Units{Experiments: 1}); !errors.Is(err, budget.ErrExhausted) {
		t.Fatal("budget overrun", err)
	}
	// Every evidence reference survives independently of the workflow state.
	for _, ref := range result.Data.History {
		r, err := blobs.Open(ctx, ref)
		must(err)
		r.Close()
	}
	t.Logf("SCENARIO_REPORT scenario=scientific-multiround backend=%s rounds=%d experiments=%d replayed=1 verified=%t elapsed=%s", backend, result.Round, result.Issued, result.Data.Verified, time.Since(start))
}

func TestScientificMultiroundScenario(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql", "redis"} {
		t.Run(backend, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			// The trusted local execution fixture has its own independent ledger.
			edb := scenariotest.Open(t, "sqlite")
			if err := edb.AutoMigrate(&executionRow{}); err != nil {
				t.Fatal(err)
			}
			blobs, err := artifact.NewFilesystem(t.TempDir(), 1<<20)
			if err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewServer(executionService(edb, blobs))
			defer srv.Close()
			exec, err := executor.NewHTTP(srv.URL, "", 10*time.Second, 1<<20)
			if err != nil {
				t.Fatal(err)
			}
			count := func() int64 {
				var n int64
				if err := edb.Model(&executionRow{}).Count(&n).Error; err != nil {
					t.Fatal(err)
				}
				return n
			}
			if backend == "redis" {
				addr := os.Getenv("STEPHARBOR_REDIS_TEST_ADDR")
				if addr == "" {
					t.Skip("requires Redis")
				}
				client := redis.NewClient(&redis.Options{Addr: addr})
				defer client.Close()
				prefix := fmt.Sprintf("multiround_%d", time.Now().UnixNano())
				base := redisqueue.Store{Client: client, Prefix: prefix}
				join := orchestration.Redis{Base: base}
				ledger, err := budget.NewRedis(client, prefix)
				if err != nil {
					t.Fatal(err)
				}
				runResearch(t, ctx, backend, base, join, join.ChildStore(), ledger, exec, blobs, count)
				return
			}
			db := scenariotest.Open(t, backend, "multiround_jobs", "multiround_events", "multiround_results", "multiround_groups", "multiround_children", "multiround_budget_ledgers", "multiround_budget_reservations")
			base := gormqueue.Store{DB: db, Tables: queue.TableNames{Jobs: "multiround_jobs", Events: "multiround_events", Results: "multiround_results"}, Wakeup: &queue.Wakeup{}}
			join, err := orchestration.NewSQL(base, "multiround")
			if err != nil {
				t.Fatal(err)
			}
			if err := join.EnsureTables(ctx); err != nil {
				t.Fatal(err)
			}
			ledger, err := budget.NewSQL(db, "multiround")
			if err != nil {
				t.Fatal(err)
			}
			if err := ledger.EnsureTables(ctx); err != nil {
				t.Fatal(err)
			}
			runResearch(t, ctx, backend, base, join, join.ChildStore(), ledger, exec, blobs, count)
		})
	}
}
