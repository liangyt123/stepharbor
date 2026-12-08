package worker

import (
	"testing"
	"time"
)

func TestSchedulingPolicyZeroValue(t *testing.T) {
	cfg := Config{}
	if cfg.Scheduling != (SchedulingPolicy{}) {
		t.Fatal("advanced policy must be opt-in")
	}
	cfg.Scheduling = SchedulingPolicy{ClaimBatch: 4, PollMin: time.Millisecond, MaxLocalSteps: 2}
	if cfg.Scheduling.ClaimBatch != 4 || cfg.Scheduling.MaxLocalSteps != 2 {
		t.Fatal("override lost")
	}
}
