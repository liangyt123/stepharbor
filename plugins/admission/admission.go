// Package admission composes the existing resource scheduler and typed
// operation policy with opt-in, bounded overload feedback.
package admission

import (
	"context"
	"errors"
	"time"

	"github.com/liangyt123/stepharbor/src/operation"
	"github.com/liangyt123/stepharbor/src/scheduler"
)

type Config struct {
	Total    int
	Lanes    map[string]int
	MaxPause time.Duration
	// Overload classifies an error and requests a cooldown. It must be
	// concurrency-safe, must not retry calls, and should ignore cancellation.
	Overload func(error) time.Duration
}

type Controller struct {
	resources *scheduler.Resources
	lanes     *scheduler.Lanes[string]
	keys      map[string]struct{}
	maxPause  time.Duration
	overload  func(error) time.Duration
}

func New(resources *scheduler.Resources, cfg Config) (*Controller, error) {
	if resources == nil || cfg.Total < 1 || cfg.Total > resources.NetworkSlots() || len(cfg.Lanes) == 0 || cfg.MaxPause < 0 || (cfg.Overload != nil && cfg.MaxPause == 0) {
		return nil, errors.New("admission: invalid resource or lane configuration")
	}
	limits := make(map[string]int, len(cfg.Lanes))
	keys := make(map[string]struct{}, len(cfg.Lanes))
	sum := 0
	for key, n := range cfg.Lanes {
		if key == "" || n < 1 || n > cfg.Total-sum {
			return nil, errors.New("admission: lane baselines must fit total capacity")
		}
		sum += n
		limits[key], keys[key] = n, struct{}{}
	}
	return &Controller{resources: resources, lanes: scheduler.NewElasticLanes(cfg.Total, limits), keys: keys, maxPause: cfg.MaxPause, overload: cfg.Overload}, nil
}

// Policy returns a resource policy for one named lane. Only errors returned
// by the actual handler can trigger feedback. Errors and results are unchanged.
func (c *Controller) Policy(key string) (operation.ResourcePolicy, error) {
	if _, ok := c.keys[key]; !ok {
		return nil, scheduler.ErrUnknownLane
	}
	base := operation.NetworkPolicy(c.resources, c.lanes, key)
	return func(ctx context.Context, run func(context.Context) error) error {
		return base(ctx, func(callCtx context.Context) error {
			err := run(callCtx)
			if err != nil && c.overload != nil && callCtx.Err() == nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
				if delay := min(c.maxPause, c.overload(err)); delay > 0 {
					c.lanes.Pause(key, delay)
				}
			}
			return err
		})
	}, nil
}

func (c *Controller) Snapshot(key string) scheduler.Snapshot {
	return c.lanes.Snapshot(key)
}
