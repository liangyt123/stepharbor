package workflow

import (
	"context"
	"fmt"
	"testing"
	"time"

	codec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/queue"
)

type pendingEvents struct{}

func (pendingEvents) Event(context.Context, string, string, time.Time) ([]byte, error) {
	return nil, queue.ErrEventPending
}

func (pendingEvents) EmitEvent(context.Context, queue.Transaction, string, string, []byte) error {
	return nil
}

type deadlineEvents struct {
	pendingEvents
	err error
}

func (e deadlineEvents) EventWithDeadline(context.Context, string, string, time.Time) ([]byte, error) {
	return nil, e.err
}

func TestHandlerUsesStoreClockForCallbackExpiry(t *testing.T) {
	plan, err := Build(Spec[string, string]{Codec: codec.RecordOptions{}, Name: "demo", Version: "1", Start: "review",
		Steps: map[string]Step[string]{
			"review": {Async: &Async[string]{
				Start: func(context.Context, StepContext, string, string) error { return nil },
				OnEvent: func(context.Context, StepContext, string, []byte) (Outcome[string], error) {
					return Outcome[string]{}, fmt.Errorf("unexpected event")
				},
				OnTimeout: func(context.Context, StepContext, string) (Outcome[string], error) {
					return Complete("timed out"), nil
				},
				Timeout: time.Minute,
			}},
		},
		Result: func(state string) string { return state },
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, tc := range []struct {
		name     string
		events   queue.Events
		deadline time.Time
		complete bool
	}{
		{"store pending despite worker clock", deadlineEvents{err: queue.ErrEventPending}, now.Add(-time.Hour), false},
		{"store expired despite worker clock", deadlineEvents{err: queue.ErrEventExpired}, now.Add(time.Hour), true},
		{"legacy events use worker clock", pendingEvents{}, now.Add(-time.Hour), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler, err := plan.Handler(tc.events)
			if err != nil {
				t.Fatal(err)
			}
			out, err := handler(context.Background(), queue.Job{
				ID: "job", Kind: "demo.review", Payload: []byte(`"pending"`),
				WaitKey: "approval", WaitUntil: tc.deadline,
			})
			if err != nil {
				t.Fatal(err)
			}
			if out.Complete != tc.complete || (out.Wait != nil) == tc.complete {
				t.Fatalf("unexpected transition: %+v", out)
			}
		})
	}
}

// Completed jobs persist only the typed result. The transient final state
// need not be serializable because it will never be resumed.
func TestCompletionSkipsCheckpointEncoding(t *testing.T) {
	type state struct {
		Unsupported chan int
	}
	plan, err := Build(Spec[state, string]{
		Name: "demo", Version: "1", Start: "finish",
		Steps: map[string]Step[state]{
			"finish": {Run: func(context.Context, StepContext, state) (Outcome[state], error) {
				return Complete(state{Unsupported: make(chan int)}), nil
			}},
		},
		Codec:  codec.RecordOptions{Encoding: codec.JSON, Compression: codec.None},
		Result: func(state) string { return "done" },
	})
	if err != nil {
		t.Fatal(err)
	}
	handler, err := plan.Handler(nil)
	if err != nil {
		t.Fatal(err)
	}
	out, err := handler(context.Background(), queue.Job{ID: "job", Kind: "demo.finish", Payload: []byte("{}")})
	if err != nil {
		t.Fatal(err)
	}
	if !out.Complete || len(out.Payload) != 0 {
		t.Fatalf("unexpected transition: %+v", out)
	}
	var result string
	if err := codec.UnmarshalRecord(out.Result, &result); err != nil || result != "done" {
		t.Fatalf("unexpected result: %q, %v", result, err)
	}
}
