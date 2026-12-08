package lifecycle

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

func TestGroupRollsBackStartupInReverseOrder(t *testing.T) {
	var order []string
	var group Group
	failure := errors.New("second component could not start")
	for _, name := range []string{"first", "second"} {
		err := group.Add(name, func(context.Context) (Runner, func(), error) {
			order = append(order, "open "+name)
			closer := func() { order = append(order, "close "+name) }
			if name == "second" {
				return nil, closer, failure
			}
			return func(context.Context) error { return errors.New("unexpected runner") }, closer, nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := group.Run(context.Background()); !errors.Is(err, failure) {
		t.Fatalf("Run returned %v", err)
	}
	want := []string{"open first", "open second", "close second", "close first"}
	if !slices.Equal(order, want) {
		t.Fatalf("startup order = %v, want %v", order, want)
	}
}

func TestGroupJoinsComponentsBeforeClosing(t *testing.T) {
	var group Group
	var order []string
	exited := make(chan struct{})
	failure := errors.New("unexpected worker failure")
	if err := group.Add("first", func(context.Context) (Runner, func(), error) {
		return func(ctx context.Context) error {
				<-ctx.Done()
				close(exited)
				return ctx.Err()
			}, func() {
				select {
				case <-exited:
				default:
					t.Error("cleanup ran before the worker exited")
				}
				order = append(order, "first")
			}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := group.Add("second", func(context.Context) (Runner, func(), error) {
		return func(context.Context) error { return failure },
			func() { order = append(order, "second") }, nil
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := group.Run(ctx); !errors.Is(err, failure) {
		t.Fatalf("Run returned %v", err)
	}
	if !slices.Equal(order, []string{"second", "first"}) {
		t.Fatalf("close order = %v", order)
	}
}

func TestStartupRollbackCancelsBeforeClosing(t *testing.T) {
	var group Group
	failure := errors.New("startup failed")
	if err := group.Add("first", func(ctx context.Context) (Runner, func(), error) {
		return func(context.Context) error { return nil }, func() {
			if ctx.Err() == nil {
				t.Error("cleanup started before cancellation")
			}
		}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := group.Add("second", func(context.Context) (Runner, func(), error) {
		return nil, nil, failure
	}); err != nil {
		t.Fatal(err)
	}
	if err := group.Run(context.Background()); !errors.Is(err, failure) {
		t.Fatal(err)
	}
}

func TestNormalExitCancelsBeforeCleanup(t *testing.T) {
	var group Group
	var order []string
	for _, name := range []string{"first", "second"} {
		if err := group.Add(name, func(ctx context.Context) (Runner, func(), error) {
			return func(context.Context) error { return nil }, func() {
				if ctx.Err() == nil {
					t.Error("cleanup observed a live component context")
				}
				order = append(order, name)
			}, nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := group.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(order, []string{"second", "first"}) {
		t.Fatalf("cleanup order: %v", order)
	}
}
