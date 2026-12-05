package worker

import (
	"testing"
	"time"
)

func TestPollBackoff(t *testing.T) {
	delay := 2 * time.Millisecond
	for _, want := range []time.Duration{4, 8, 16, 32, 64, 100, 100} {
		delay = nextPollDelay(delay, 100*time.Millisecond)
		if delay != want*time.Millisecond {
			t.Fatalf("delay=%v want=%v", delay, want*time.Millisecond)
		}
	}
}
