package service_test

import appstorage "github.com/liangyt123/stepharbor/plugins/storage/application"

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor"
	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/recovery"
	"github.com/liangyt123/stepharbor/src/search"
	"github.com/liangyt123/stepharbor/src/service"
	"github.com/liangyt123/stepharbor/src/workflow"
)

func TestRegisteredHandles(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: appstorage.SQLite(filepath.Join(t.TempDir(), "handles.db")), Workers: 2, RecordCodec: recordcodec.RecordOptions{}})
	must(err)
	defer app.Close()
	task, err := stepharbor.BindTask(app, "double", "1", func(_ context.Context, n int) (int, error) {
		if n == 0 {
			return 0, recovery.Permanent(errors.New("fixture failure"))
		}
		return n * 2, nil
	})
	must(err)
	plan, err := workflow.Flow(recordcodec.RecordOptions{}, "flow", "1", func(n int) int { return n }, workflow.Transform("add", func(_ context.Context, n int) (int, error) { return n + 1, nil }))
	must(err)
	flow, err := stepharbor.Bind(app, plan)
	must(err)
	child, err := workflow.Flow(recordcodec.RecordOptions{}, "evaluation", "1", func(n int) int { return n }, workflow.Transform("identity", func(_ context.Context, n int) (int, error) { return n, nil }))
	must(err)
	s, err := stepharbor.BindSearch(app, "search", "1", search.Limits{MaxRounds: 4, MaxPerRound: 1, MaxCandidates: 4, RoundTimeout: time.Second}, search.Strategy[int, int, int]{
		Generate: func(_ context.Context, n, _ int) ([]int, error) { return []int{n + 1}, nil },
		Update: func(_ context.Context, n int, e []search.Evaluation[int, int]) (int, error) {
			if len(e) != 1 || e[0].Failed || e[0].Cancelled {
				return n, errors.New("evaluation failed")
			}
			return e[0].Value, nil
		},
		Stop: func(n int) bool { return n >= 3 },
	}, child)
	must(err)
	registry := service.NewRegistry()
	descriptor := func(name, kind string) service.Descriptor {
		return service.Descriptor{Name: name, Kind: kind, Description: "fixture", InputSchema: json.RawMessage(`{"type":"integer"}`)}
	}
	validate := func(n int) error {
		if n < 0 || n > 100 {
			return errors.New("invalid integer")
		}
		return nil
	}
	must(service.RegisterHandle(registry, descriptor("double", "task"), task, validate))
	must(service.RegisterHandle(registry, descriptor("flow", "workflow"), flow, validate))
	must(service.RegisterHandle(registry, descriptor("search", "search"), s, validate))
	must(app.Start(ctx))
	call := func(operation, capability, id, input string) service.Response {
		return registry.Call(ctx, service.Request{Operation: operation, Capability: capability, RunID: id, Input: json.RawMessage(input)})
	}
	want := func(r service.Response, code string) {
		t.Helper()
		if code == "" && r.Error != nil || code != "" && (r.Error == nil || r.Error.Code != code) {
			t.Fatalf("response=%+v want=%s", r, code)
		}
	}
	await := func(capability, id string) service.Response {
		t.Helper()
		for {
			r := call("result", capability, id, "")
			if r.Error == nil || r.Error.Code != "not_ready" {
				return r
			}
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
	want(call("validate", "double", "", "101"), "invalid_input")
	want(call("create", "double", "bad", "1"), "invalid_operation")
	want(call("submit", "double", "run", "21"), "")
	want(call("submit", "double", "run", "99"), "already_exists")
	got := await("double", "run")
	want(got, "")
	if got.Data.(map[string]any)["value"] != 42 {
		t.Fatal(got)
	}
	want(call("submit", "flow", "run", "5"), "")
	got = await("flow", "run")
	want(got, "")
	if got.Data.(map[string]any)["value"] != 6 {
		t.Fatal(got)
	}
	want(call("submit", "search", "run", "1"), "")
	got = await("search", "run")
	want(got, "")
	if v := got.Data.(map[string]any)["value"].(search.State[int, int]); v.Data != 3 || v.Status != search.Converged {
		t.Fatal(v)
	}
	want(call("submit", "double", "failed", "0"), "")
	want(await("double", "failed"), "job_failed")
}
