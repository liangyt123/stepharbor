// Package tuning selects existing worker policies without replacing the
// scheduler, persistence controller, or application lifecycle.
package tuning

import (
	"fmt"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/src/worker"
)

// ByRole creates a ConfigureWorker callback. Missing roles retain the
// application profile. The configuration is copied and validated up front.
func ByRole(profiles map[stepharbor.WorkerRole]worker.PerformanceProfile) (func(stepharbor.WorkerInfo, *worker.Config) error, error) {
	copyProfiles := make(map[stepharbor.WorkerRole]worker.PerformanceProfile, len(profiles))
	for role, profile := range profiles {
		switch role {
		case stepharbor.StandaloneWorker, stepharbor.CoordinatorWorker, stepharbor.ChildWorker:
		default:
			return nil, fmt.Errorf("tuning: unknown worker role %q", role)
		}
		switch profile {
		case worker.Auto, worker.Latency, worker.Throughput:
		default:
			return nil, fmt.Errorf("tuning: unknown performance profile %q", profile)
		}
		copyProfiles[role] = profile
	}
	return func(info stepharbor.WorkerInfo, cfg *worker.Config) error {
		if cfg == nil {
			return fmt.Errorf("tuning: worker configuration is required")
		}
		if profile, ok := copyProfiles[info.Role]; ok {
			cfg.Performance = profile
		}
		return nil
	}, nil
}
