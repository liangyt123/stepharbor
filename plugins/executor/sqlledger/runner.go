package sqlledger

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/liangyt123/stepharbor/plugins/executor"
	"github.com/liangyt123/stepharbor/src/lifecycle"
)

// RunnerConfig is deliberately separate from workflow scheduling. Execute
// must return an authoritative terminal status, or an error if the outcome
// is uncertain. Returning an error does not manufacture a terminal failure.
type RunnerConfig struct {
	Workers    int
	Lease      time.Duration
	Poll       time.Duration
	Repeatable bool
	Execute    func(context.Context, executor.Spec) (executor.Status, error)
	Notify     func(context.Context, Record) error
	OnError    func(error)
}

// Run owns a bounded pool and a notification loop until ctx is canceled.
// Claims and notification batches are bounded; notification is at-least-once.
// Repeatable must only be enabled for safe-to-recompute work. The callback
// must honor cancellation, and real external effects need their own fencing
// or idempotency. All loops join before Run returns.
func (l *Ledger) Run(ctx context.Context, cfg RunnerConfig) error {
	return l.run(ctx, nil, cfg)
}

// Component adapts the runner to the application dependency phase.
func (l *Ledger) Component(cfg RunnerConfig) lifecycle.DrainingComponent {
	return func(_ context.Context, drain <-chan struct{}) (lifecycle.Runner, func(), error) {
		return func(ctx context.Context) error { return l.run(ctx, drain, cfg) }, nil, nil
	}
}

func (l *Ledger) run(ctx context.Context, drain <-chan struct{}, cfg RunnerConfig) error {
	if ctx == nil || cfg.Execute == nil || cfg.Notify == nil || cfg.Workers < 1 || cfg.Workers > 1000 || !validLease(cfg.Lease) || cfg.Poll <= 0 {
		return executor.ErrInvalid
	}
	var wg sync.WaitGroup
	claimCtx, stopClaims := context.WithCancel(ctx)
	defer stopClaims()
	if drain != nil {
		go func() {
			select {
			case <-drain:
				stopClaims()
			case <-claimCtx.Done():
			}
		}()
	}
	report := func(err error) {
		if err != nil && ctx.Err() == nil && cfg.OnError != nil {
			cfg.OnError(err)
		}
	}
	claim := l.Claim
	if cfg.Repeatable {
		claim = l.ReclaimRepeatable
	}
	for range cfg.Workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for claimCtx.Err() == nil {
				records, err := claim(claimCtx, 1, cfg.Lease)
				report(err)
				for _, r := range records {
					report(l.execute(ctx, cfg, r))
				}
				if len(records) == 0 || err != nil {
					if !wait(claimCtx, cfg.Poll) {
						return
					}
				}
			}
		}()
	}
	workersDone := make(chan struct{})
	go func() { wg.Wait(); close(workersDone) }()
	notifyCtx, stopNotify := context.WithCancel(ctx)
	defer stopNotify()
	notifierDone := make(chan struct{})
	go func() {
		defer close(notifierDone)
		for notifyCtx.Err() == nil {
			records, err := l.Undelivered(notifyCtx, 64)
			report(err)
			if err == nil {
				for _, r := range records {
					if notifyCtx.Err() != nil {
						return
					}
					notifyCtx, cancel := context.WithTimeout(notifyCtx, cfg.Lease)
					err := cfg.Notify(notifyCtx, r)
					if err == nil {
						err = l.AckNotification(notifyCtx, r.Spec.ID)
					}
					cancel()
					report(err)
				}
			}
			if !wait(notifyCtx, cfg.Poll) {
				return
			}
		}
	}()
	<-workersDone
	stopNotify()
	<-notifierDone
	return nil
}

func wait(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (l *Ledger) execute(ctx context.Context, cfg RunnerConfig, record Record) error {
	work, cancel := context.WithCancel(ctx)
	defer cancel()
	// Renewal continues until completion is acknowledged. An error cancels
	// the handler; the original fence still guards all terminal writes.
	renewed := make(chan error, 1)
	go func() {
		tick := time.NewTicker(cfg.Lease / 3)
		defer tick.Stop()
		for {
			select {
			case <-work.Done():
				renewed <- nil
				return
			case <-tick.C:
				renewCtx, stop := context.WithTimeout(work, cfg.Lease/3)
				err := l.Renew(renewCtx, record, cfg.Lease)
				stop()
				if err != nil {
					cancel()
					renewed <- err
					return
				}
			}
		}
	}()
	status, err := cfg.Execute(work, record.Spec)
	committed := false
	if err == nil {
		err = work.Err()
	}
	if err == nil {
		persist, stop := context.WithTimeout(work, cfg.Lease/3)
		err = l.Finish(persist, record, status)
		stop()
		committed = err == nil
	}
	cancel()
	renewErr := <-renewed
	if committed {
		// A concurrent renewal can observe the acknowledged terminal state.
		return nil
	}
	return errors.Join(err, renewErr)
}
