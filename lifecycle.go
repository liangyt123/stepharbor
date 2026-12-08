package stepharbor

import (
	"context"
	"errors"
	"fmt"

	"github.com/liangyt123/stepharbor/src/engine"
	"github.com/liangyt123/stepharbor/src/lifecycle"
)

// DrainPhase selects when a component stops accepting work.
type DrainPhase uint8

const (
	DrainIngress DrainPhase = iota + 1
	DrainDependency
)

// ComponentOption selects a single component and its lifecycle policy.
type ComponentOption struct {
	open     lifecycle.Component
	draining lifecycle.DrainingComponent
	phase    DrainPhase
}

// WithComponent registers an ordinary component. Managed services use
// lifecycle.Manage to adapt their Start and Close methods.
func WithComponent(open lifecycle.Component) ComponentOption {
	return ComponentOption{open: open}
}

// WithDrain registers a component that drains before or after workers.
func WithDrain(phase DrainPhase, open lifecycle.DrainingComponent) ComponentOption {
	return ComponentOption{phase: phase, draining: open}
}

// Use registers a component before Start, with an explicit drain policy
// when necessary. All extension registrations share one identity check.
func (a *App) Use(name string, option ComponentOption) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.started || a.closed || name == "" {
		return errors.New("stepharbor: valid component required before Start")
	}
	key := "extension:" + name
	if a.registered[key] {
		return fmt.Errorf("stepharbor: duplicate component %q", name)
	}
	open := option.open
	var stopped chan struct{}
	if option.phase != 0 {
		var drain <-chan struct{}
		switch option.phase {
		case DrainIngress:
			drain = a.ingressDrain
		case DrainDependency:
			drain = a.dependencyDrain
		default:
			return errors.New("stepharbor: invalid drain phase")
		}
		if option.draining == nil {
			return errors.New("stepharbor: draining component is required")
		}
		stopped = make(chan struct{})
		open = func(ctx context.Context) (lifecycle.Runner, func(), error) {
			run, cleanup, err := option.draining(ctx, drain)
			if err != nil || run == nil {
				return run, cleanup, err
			}
			return func(ctx context.Context) error {
				defer close(stopped)
				return run(ctx)
			}, cleanup, nil
		}
	}
	if open == nil {
		return errors.New("stepharbor: component is required")
	}
	if err := a.engine.Use(engine.WithComponent(key, open)); err != nil {
		return err
	}
	a.registered[key] = true
	switch option.phase {
	case DrainIngress:
		a.ingressDone = append(a.ingressDone, stopped)
	case DrainDependency:
		a.dependencyDone = append(a.dependencyDone, stopped)
	}
	return nil
}

func (a *App) drainAndClose(ctx context.Context) error {
	a.mu.Lock()
	if !a.started || a.closed {
		a.mu.Unlock()
		return a.Abort()
	}
	close(a.ingressDrain)
	a.mu.Unlock()
	wait := func(group []<-chan struct{}) error {
		for _, stopped := range group {
			select {
			case <-stopped:
			case <-a.done:
				return ErrNotRunning
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	}
	if err := wait(a.ingressDone); err != nil {
		return errors.Join(err, a.Abort())
	}
	a.mu.Lock()
	if !a.draining {
		a.draining = true
		close(a.drain)
	}
	a.mu.Unlock()
	if err := wait(a.workerDone); err != nil {
		return errors.Join(err, a.Abort())
	}
	close(a.dependencyDrain)
	if err := wait(a.dependencyDone); err != nil {
		return errors.Join(err, a.Abort())
	}
	return a.Abort()
}
