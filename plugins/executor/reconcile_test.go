package executor

import (
	"context"
	"errors"
	"testing"
	"time"
)

type reconcileFixture struct {
	status                  Status
	err                     error
	submits, reads, cancels int
}

func (f *reconcileFixture) Submit(context.Context, Spec) (Status, error) {
	f.submits++
	return f.status, f.err
}

func (f *reconcileFixture) Inspect(context.Context, string) (Status, error) {
	f.reads++
	return f.status, f.err
}

func (f *reconcileFixture) Cancel(context.Context, string) (Status, error) {
	f.cancels++
	return f.status, f.err
}

func TestConfirmedActions(t *testing.T) {
	ctx := context.Background()
	spec := Spec{ID: "job", Kind: "test", Deadline: time.Now().Add(time.Minute)}
	f := &reconcileFixture{status: Status{ID: spec.ID, State: Running}}
	status, err := SubmitConfirmed(ctx, f, spec)
	if err != nil || status.State != Running || f.submits != 1 || f.reads != 0 {
		t.Fatalf("status=%+v err=%v fixture=%+v", status, err, f)
	}
	f.err = ErrMissing
	if _, err := InspectConfirmed(ctx, f, spec.ID); !errors.Is(err, ErrMissing) || f.submits != 1 || f.reads != 1 {
		t.Fatalf("missing inspection triggered submission: err=%v fixture=%+v", err, f)
	}
	f.err = nil
	f.status.ID = "wrong"
	if _, err := InspectConfirmed(ctx, f, spec.ID); !errors.Is(err, ErrInvalid) {
		t.Fatalf("accepted wrong identity: %v", err)
	}
	f.status = Status{ID: spec.ID, State: Running}
	status, err = CancelConfirmed(ctx, f, spec.ID)
	if err != nil || status.State.Terminal() || f.cancels != 1 {
		t.Fatalf("cancel inferred terminal: status=%+v err=%v", status, err)
	}
	f.status.State = Succeeded
	status, err = CancelConfirmed(ctx, f, spec.ID)
	if err != nil || status.State != Succeeded {
		t.Fatalf("terminal result lost: status=%+v err=%v", status, err)
	}
}

func TestConfirmedActionsRejectInvalidAndCanceled(t *testing.T) {
	f := &reconcileFixture{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := InspectConfirmed(ctx, f, "job"); !errors.Is(err, context.Canceled) {
		t.Fatalf("err=%v", err)
	}
	if _, err := CancelConfirmed(context.Background(), f, "invalid/id"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("err=%v", err)
	}
	if _, err := SubmitConfirmed(context.Background(), f, Spec{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("err=%v", err)
	}
	if f.submits+f.reads+f.cancels != 0 {
		t.Fatalf("invalid request reached remote: %+v", f)
	}
}

func TestConfirmedAmbiguousSubmitDoesNotRetry(t *testing.T) {
	ambiguous := errors.New("response lost")
	f := &reconcileFixture{err: ambiguous}
	spec := Spec{ID: "job", Kind: "test", Deadline: time.Now().Add(time.Minute)}
	if _, err := SubmitConfirmed(context.Background(), f, spec); !errors.Is(err, ambiguous) || f.submits != 1 || f.reads != 0 {
		t.Fatalf("unexpected retry: err=%v fixture=%+v", err, f)
	}
	f.err = nil
	f.status = Status{ID: spec.ID, State: Succeeded}
	if status, err := InspectConfirmed(context.Background(), f, spec.ID); err != nil || status.State != Succeeded || f.submits != 1 || f.reads != 1 {
		t.Fatalf("reconciliation failed: status=%+v err=%v fixture=%+v", status, err, f)
	}
}
