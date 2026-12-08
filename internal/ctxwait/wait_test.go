package ctxwait

import (
	"context"
	"testing"
	"time"
)

func TestWait(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if Wait(ctx, time.Hour) {
		t.Fatal("canceled wait reported elapsed timer")
	}
	if !Wait(context.Background(), 0) {
		t.Fatal("elapsed timer reported cancellation")
	}
}
