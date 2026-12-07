package executor

import (
	"testing"
	"time"
)

func TestDockerLimits(t *testing.T) {
	valid := DockerLimits{MemoryMiB: 4096, CPUs: 2, PIDs: 128, TmpMiB: 64, Timeout: 90 * time.Second}
	if !valid.valid() {
		t.Fatal("rejected Mathlib profile")
	}
	for _, mutate := range []func(*DockerLimits){func(l *DockerLimits) { l.MemoryMiB = 0 }, func(l *DockerLimits) { l.MemoryMiB = 16385 }, func(l *DockerLimits) { l.CPUs = 9 }, func(l *DockerLimits) { l.PIDs = 0 }, func(l *DockerLimits) { l.TmpMiB = 257 }, func(l *DockerLimits) { l.Timeout = 6 * time.Minute }} {
		l := valid
		mutate(&l)
		if l.valid() {
			t.Fatalf("accepted %+v", l)
		}
	}
}
