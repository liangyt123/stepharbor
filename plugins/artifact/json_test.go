package artifact

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestReadJSON(t *testing.T) {
	ctx := context.Background()
	store, err := NewFilesystem(t.TempDir(), 1024)
	if err != nil {
		t.Fatal(err)
	}
	type report struct {
		Value int
	}
	ref, err := store.Put(ctx, strings.NewReader(`{"Value":7}`), "application/json")
	if err != nil {
		t.Fatal(err)
	}
	got, err := ReadJSON[report](ctx, store, ref, 64)
	if err != nil || got.Value != 7 {
		t.Fatalf("got=%v err=%v", got, err)
	}
	if _, err := ReadJSON[report](ctx, store, ref, ref.Size-1); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("expected size error, got %v", err)
	}
	bad, err := store.Put(ctx, strings.NewReader(`{"Value":7} {}`), "application/json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ReadJSON[report](ctx, store, bad, 64); err == nil {
		t.Fatal("accepted trailing JSON")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := ReadJSON[report](cancelled, store, ref, 64); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}
