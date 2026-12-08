package tuning

import (
	"testing"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/src/worker"
)

func TestByRole(t *testing.T) {
	profiles := map[stepharbor.WorkerRole]worker.PerformanceProfile{stepharbor.CoordinatorWorker: worker.Latency, stepharbor.ChildWorker: worker.Auto}
	configure, err := ByRole(profiles)
	if err != nil {
		t.Fatal(err)
	}
	profiles[stepharbor.CoordinatorWorker] = worker.Throughput
	for _, tc := range []struct {
		role stepharbor.WorkerRole
		want worker.PerformanceProfile
	}{
		{stepharbor.CoordinatorWorker, worker.Latency},
		{stepharbor.ChildWorker, worker.Auto},
		{stepharbor.StandaloneWorker, worker.Throughput},
	} {
		cfg := worker.Config{Performance: worker.Throughput, Concurrency: 7}
		if err := configure(stepharbor.WorkerInfo{Role: tc.role}, &cfg); err != nil || cfg.Performance != tc.want || cfg.Concurrency != 7 {
			t.Fatalf("role=%s cfg=%+v err=%v", tc.role, cfg, err)
		}
	}
}

func TestInvalidProfile(t *testing.T) {
	if _, err := ByRole(map[stepharbor.WorkerRole]worker.PerformanceProfile{"unknown": worker.Auto}); err == nil {
		t.Fatal("accepted unknown role")
	}
	if _, err := ByRole(map[stepharbor.WorkerRole]worker.PerformanceProfile{stepharbor.ChildWorker: "unknown"}); err == nil {
		t.Fatal("accepted unknown profile")
	}
}
