package stepharbor_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/internal/scenariotest"
	"github.com/liangyt123/stepharbor/plugins/storage/gorm"
	"github.com/liangyt123/stepharbor/plugins/storage/preset"
	"github.com/liangyt123/stepharbor/plugins/workflow"
	"github.com/liangyt123/stepharbor/src/dag"
	gormdb "gorm.io/gorm"
)

// Application-owned receipt, not a second scheduler or a framework table.
type admittedDefinition struct {
	RunID   string `gorm:"primaryKey"`
	Digest  string
	Context string
}

var errAdmissionUnverified = errors.New("graph admission could not be verified")

// Before starting a single-run worker, verify the expected admission with one
// indexed read. The physical ID includes the binding version; the compiled
// digest covers nodes, ordered dependency edges, versions and entered inputs.
// Context identifies any immutable caller configuration not in the definition.
func verifyAdmission(ctx context.Context, db *gormdb.DB, expected admittedDefinition) error {
	var admitted admittedDefinition
	if err := db.WithContext(ctx).Take(&admitted, "run_id = ?", expected.RunID).Error; err != nil {
		if errors.Is(err, gormdb.ErrRecordNotFound) {
			return errAdmissionUnverified
		}
		return err
	}
	if admitted != expected {
		return errAdmissionUnverified
	}
	return nil
}

// This example treats a lost submission acknowledgement as "unknown", not
// "retry the work". It never matches an existing run by node IDs alone.
func TestDAGReattachVerifiesAdmission(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	const logicalID = "order-42"
	const callerContext = "policy-v1"
	db := scenariotest.Open(t, "sqlite")
	must(t, db.AutoMigrate(&admittedDefinition{}))
	cfg := preset.SQL(gorm.Store{DB: db}, "admission_reconcile", preset.WithWorkers(1))

	var prepared, applied atomic.Int32
	type value struct{ N int }
	decode := func(raw json.RawMessage) (value, error) {
		var v value
		err := json.Unmarshal(raw, &v)
		return v, err
	}
	registry := workflow.NewRegistry()
	for _, stage := range []struct {
		name  string
		calls *atomic.Int32
	}{{"prepare", &prepared}, {"apply", &applied}} {
		must(t, registry.Register(workflow.Capability{
			Name: stage.name, Version: "1", Description: "Synthetic arithmetic stage",
			InputSchema: json.RawMessage(`{"type":"object","required":["N"]}`),
			Validate:    func(raw json.RawMessage) error { _, err := decode(raw); return err },
			Execute: func(_ context.Context, raw json.RawMessage, parents []dag.Parent[workflow.Result]) (json.RawMessage, error) {
				stage.calls.Add(1)
				out, err := decode(raw)
				if err != nil {
					return nil, err
				}
				for _, p := range parents {
					prior, err := decode(p.Value.Output)
					if err != nil {
						return nil, err
					}
					out.N += prior.N
				}
				return json.Marshal(out)
			},
		}))
	}
	open := func() (*stepharbor.App, *workflow.Binding) {
		t.Helper()
		app, err := stepharbor.Open(ctx, cfg)
		must(t, err)
		t.Cleanup(func() {
			if err := app.Close(); err != nil {
				t.Errorf("close application: %v", err)
			}
		})
		binding, err := workflow.BindDAG(app, cfg.RecordCodec, "review-admission", "1", dag.Limits{MaxNodes: 2, MaxParallel: 1}, registry)
		must(t, err)
		return app, binding
	}
	definition := func(input string, parents ...string) workflow.Definition {
		return workflow.Definition{ID: "review", Version: "1", Nodes: []workflow.Node{
			{ID: "a", Capability: "prepare", CapabilityVersion: "1", Input: json.RawMessage(`{"N":7}`)},
			{ID: "b", Capability: "apply", CapabilityVersion: "1", Input: json.RawMessage(input), DependsOn: parents},
		}}
	}

	first, submitter := open()
	must(t, first.Start(ctx))
	original, err := submitter.Compile(definition(`{"N":1}`, "a"))
	must(t, err)
	receipt := admittedDefinition{submitter.Handle.RunID(logicalID), original.Digest, callerContext}
	// Inject response loss at the caller boundary only after Submit commits.
	// The caller sees an ambiguous error, not an admission acknowledgement.
	lost := errors.New("submission response lost")
	submit := func() error {
		if err := submitter.Handle.Submit(ctx, logicalID, original.Nodes, gorm.Write(
			func(tx *gormdb.DB) error { return tx.Create(&receipt).Error },
		)); err != nil {
			return err
		}
		return lost
	}
	if err := submit(); !errors.Is(err, lost) {
		t.Fatalf("response loss fixture did not reach the commit boundary: %v", err)
	}
	must(t, first.Close())

	reopened, observer := open()
	expected := func(d workflow.Definition, config string) admittedDefinition {
		t.Helper()
		compiled, err := observer.Compile(d)
		must(t, err)
		return admittedDefinition{observer.Handle.RunID(logicalID), compiled.Digest, config}
	}
	for _, tc := range []struct {
		name string
		want admittedDefinition
	}{
		{"changed edge, same node IDs", expected(definition(`{"N":1}`), callerContext)},
		{"changed input, same node IDs", expected(definition(`{"N":9}`, "a"), callerContext)},
		{"changed caller configuration", expected(definition(`{"N":1}`, "a"), "policy-v2")},
	} {
		if err := verifyAdmission(ctx, db, tc.want); !errors.Is(err, errAdmissionUnverified) {
			t.Errorf("%s: wanted admission refusal, got %v", tc.name, err)
		}
	}
	must(t, verifyAdmission(ctx, db, expected(definition(`{"N":1}`, "a"), callerContext)))
	must(t, reopened.Start(ctx))
	result, err := observer.Handle.Await(ctx, logicalID)
	must(t, err)
	out, err := decode(result.Values["b"].Output)
	must(t, err)
	if !result.Done() || out.N != 8 || prepared.Load() != 1 || applied.Load() != 1 {
		t.Fatalf("reattach: result=%+v output=%+v prepare=%d apply=%d", result, out, prepared.Load(), applied.Load())
	}

	// A pre-receipt legacy graph can exist and even be done, but there is
	// still no proof it matches this request. Never guess or resubmit.
	must(t, db.WithContext(ctx).Delete(&receipt).Error)
	snapshot, err := observer.Handle.Snapshot(ctx, logicalID)
	must(t, err)
	if !snapshot.Done() {
		t.Fatal("expected the original completed graph to remain")
	}
	if err := verifyAdmission(ctx, db, receipt); !errors.Is(err, errAdmissionUnverified) {
		t.Fatalf("missing receipt: wanted admission refusal, got %v", err)
	}
	t.Logf("reattached existing run without resubmission: result=%d prepare=%d apply=%d", out.N, prepared.Load(), applied.Load())
}
