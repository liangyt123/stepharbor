package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/examples/internal/exampletest"
	"github.com/liangyt123/stepharbor/plugins/artifact"
	"github.com/liangyt123/stepharbor/plugins/executor"
	"github.com/liangyt123/stepharbor/src/search"
	"github.com/liangyt123/stepharbor/src/workflow"
)

func TestTestingPlatformScenario(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql", "redis"} {
		t.Run(backend, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			f := exampletest.Open(t, ctx, backend, "test_platform")
			blobs, err := artifact.NewFilesystem(t.TempDir(), 1<<20)
			exampletest.Must(t, err)
			remote := &matrixRunner{records: map[string]testExecution{}, blobs: blobs}
			server := httptest.NewServer(remote)
			defer server.Close()
			client, err := executor.NewHTTP(server.URL, "", 5*time.Second, 1<<20)
			exampletest.Must(t, err)
			child, err := matrixChild(client, blobs)
			exampletest.Must(t, err)
			p, err := search.Build("test-pipeline", "1", search.Limits{MaxRounds: 4, MaxPerRound: 8, MaxCandidates: 16, RoundTimeout: 15 * time.Second}, matrixStrategy(), child, f.Join)
			exampletest.Must(t, err)
			makeSuite := func(want int) Pipeline {
				return Pipeline{Revision: "demo-revision", Deadline: time.Now().UTC().Add(45 * time.Second), Stages: []Stage{
					{Name: "unit", Environments: []string{"linux", "windows"}, Cases: []TestCase{{ID: "basic", Input: "1", Want: want}, {ID: "transient", Input: "2", Want: 2}}, RetryInfrastructure: true},
					{Name: "integration", Environments: []string{"linux", "windows"}, Cases: []TestCase{{ID: "boundary", Input: "0", Want: 0}}},
				}}
			}
			// Initial fan-out is durable. Recreate plans and replay one leased
			// child after its remote report exists, before acknowledging it.
			exampletest.Submit(t, ctx, f.Base, p, "green-matrix", search.State[Pipeline, MatrixCase]{Data: makeSuite(1)})
			jobs, err := f.Base.Claim(ctx, "test-pipeline.*", "1", 1, time.Minute)
			exampletest.Must(t, err)
			if len(jobs) != 1 {
				t.Fatal(jobs)
			}
			h, err := p.Handler(f.Base)
			exampletest.Must(t, err)
			tr, err := h(ctx, jobs[0])
			exampletest.Must(t, err)
			exampletest.Must(t, f.Base.Apply(ctx, jobs[0], tr))
			jobs, err = f.Child.Claim(ctx, "matrix-check.*", "1", 1, time.Minute)
			exampletest.Must(t, err)
			if len(jobs) != 1 {
				t.Fatal(jobs)
			}
			ch, err := child.Handler(f.Base)
			exampletest.Must(t, err)
			first, err := ch(ctx, jobs[0])
			exampletest.Must(t, err)
			child, err = matrixChild(client, blobs)
			exampletest.Must(t, err)
			ch, err = child.Handler(f.Base)
			exampletest.Must(t, err)
			again, err := ch(ctx, jobs[0])
			exampletest.Must(t, err)
			if !bytes.Equal(first.Result, again.Result) {
				t.Fatal("replay changed result")
			}
			exampletest.Must(t, f.Child.Apply(ctx, jobs[0], again))
			p, err = search.Build("test-pipeline", "1", search.Limits{MaxRounds: 4, MaxPerRound: 8, MaxCandidates: 16, RoundTimeout: 15 * time.Second}, matrixStrategy(), child, f.Join)
			exampletest.Must(t, err)
			pw, err := p.NewWorker(f.Base, f.Base, exampletest.Config(t, 2))
			exampletest.Must(t, err)
			cw, err := child.NewWorker(f.Child, f.Base, exampletest.Config(t, 4))
			exampletest.Must(t, err)
			stop := exampletest.Start(t, ctx, pw, cw)
			defer stop()
			green := exampletest.Await(t, ctx, f.Base, p, "green-matrix")
			if !releaseGate(green) || green.Round != 3 || green.Issued != 7 || len(green.Data.History) != 7 {
				t.Fatal(green)
			}
			remote.mu.Lock()
			n := len(remote.records)
			remote.mu.Unlock()
			if n != 7 {
				t.Fatal("duplicate remote execution", n)
			}
			for i, r := range green.Data.History {
				if i < 5 && r.Stage != "unit" || i >= 5 && r.Stage != "integration" {
					t.Fatal("gate order", r)
				}
				reader, err := blobs.Open(ctx, r.Evidence)
				exampletest.Must(t, err)
				reader.Close()
			}
			exampletest.Submit(t, ctx, f.Base, p, "red-matrix", search.State[Pipeline, MatrixCase]{Data: makeSuite(9)})
			red := exampletest.Await(t, ctx, f.Base, p, "red-matrix")
			if releaseGate(red) || !red.Data.Done || red.Issued != 4 || red.Round != 1 {
				t.Fatal(red)
			}
			for _, r := range red.Data.History {
				if r.Stage != "unit" || r.Attempt != 1 {
					t.Fatal("blocked stage or retry executed", r)
				}
			}
			remote.mu.Lock()
			n = len(remote.records)
			remote.mu.Unlock()
			if n != 11 {
				t.Fatal("wrong remote count", n)
			}
			// Migrate the former basic harness coverage to the same platform:
			// persistent infrastructure failure retries once and never releases.
			outage := makeSuite(1)
			outage.Stages[0].Cases = []TestCase{{ID: "unavailable", Input: "1", Want: 1}}
			outage.Stages[0].Environments = []string{"linux"}
			exampletest.Submit(t, ctx, f.Base, p, "outage-matrix", search.State[Pipeline, MatrixCase]{Data: outage})
			failed := exampletest.Await(t, ctx, f.Base, p, "outage-matrix")
			if releaseGate(failed) || !failed.Data.Done || failed.Round != 2 || failed.Issued != 2 || len(failed.Data.History) != 2 {
				t.Fatal(failed)
			}
			for i, r := range failed.Data.History {
				if r.Stage != "unit" || r.Attempt != i+1 || r.Outcome != InfrastructureFailure {
					t.Fatal(r)
				}
			}
			remote.mu.Lock()
			n = len(remote.records)
			remote.mu.Unlock()
			if n != 13 {
				t.Fatal("unexpected execution count", n)
			}
			t.Logf("SCENARIO_REPORT scenario=testing-platform backend=%s green_attempts=%d blocked_attempts=%d outage_attempts=%d remote_executions=%d", backend, green.Issued, red.Issued, failed.Issued, n)
		})
	}
}

type queuedRunner struct {
	id          string
	status      executor.Status
	submissions int
}

func (q *queuedRunner) Submit(_ context.Context, s executor.Spec) (executor.Status, error) {
	q.id = s.ID
	q.submissions++
	return executor.Status{ID: s.ID, State: executor.Queued}, nil
}
func (q *queuedRunner) Inspect(_ context.Context, id string) (executor.Status, error) {
	if id != q.id {
		return executor.Status{}, errors.New("wrong execution")
	}
	return q.status, nil
}
func (q *queuedRunner) Cancel(context.Context, string) (executor.Status, error) {
	return executor.Status{}, errors.New("not implemented")
}
func TestMatrixCallbackAndTimeout(t *testing.T) {
	ctx := context.Background()
	blobs, err := artifact.NewFilesystem(t.TempDir(), 1<<20)
	exampletest.Must(t, err)
	runner := &queuedRunner{}
	p, err := matrixChild(runner, blobs)
	exampletest.Must(t, err)
	m := MatrixCase{Stage: "unit", Environment: "linux", Revision: "rev", Case: TestCase{ID: "ok", Input: "1", Want: 1}, Attempt: 1, Deadline: time.Now().Add(time.Minute)}
	info := workflow.StepContext{JobID: "matrix-child"}
	out, err := p.Execute(ctx, "run", info, m)
	exampletest.Must(t, err)
	if out.Wait == nil || runner.submissions != 1 {
		t.Fatal(out)
	}
	raw, err := json.Marshal(Evidence{ExecutionID: runner.id, Outcome: Pass, Detail: "ok"})
	exampletest.Must(t, err)
	ref, err := blobs.Put(ctx, bytes.NewReader(raw), "application/json")
	exampletest.Must(t, err)
	runner.status = executor.Status{ID: runner.id, State: executor.Succeeded, Output: []artifact.Ref{ref}}
	info.WaitKey = out.Wait.Key
	info.HasEvent = true
	res, err := p.Execute(ctx, "run", info, out.State)
	exampletest.Must(t, err)
	if !res.Complete || res.State.Result.Outcome != Pass || runner.submissions != 1 {
		t.Fatal(res)
	}
	info.HasEvent = false
	info.TimedOut = true
	timeout, err := p.Execute(ctx, "run", info, out.State)
	exampletest.Must(t, err)
	if !timeout.Complete || timeout.State.Result.Outcome != Unresolved {
		t.Fatal(timeout)
	}
	if releaseGate(search.State[Pipeline, MatrixCase]{Status: search.TimedOut, Data: Pipeline{Done: true, ReleaseAllowed: true}}) {
		t.Fatal("timeout authorized release")
	}
}
