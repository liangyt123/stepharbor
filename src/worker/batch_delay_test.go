package worker

import (
	"testing"
	"time"
)

func TestAdaptiveBatchDelay(t *testing.T) {
	p := newBatchDelay(500 * time.Microsecond)
	if p.wait(time.Second, 1) != 0 {
		t.Fatal("isolated request delayed")
	}
	if p.wait(0, 2) != 500*time.Microsecond {
		t.Fatal("initial window")
	}
	for range 10 {
		p.observe(1, 8)
	}
	if p.wait(0, 1) != 25*time.Microsecond {
		t.Fatal("minimum window")
	}
	for range 10 {
		p.observe(8, 8)
	}
	if p.wait(0, 2) != 500*time.Microsecond {
		t.Fatal("maximum window")
	}
}
