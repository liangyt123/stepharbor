package stepharbor

import (
	"context"
	"errors"
	"fmt"

	"github.com/liangyt123/stepharbor/src/engine"
	"github.com/liangyt123/stepharbor/src/lifecycle"
)

// UseIngress registers a service that stops admission and joins its
// accepted requests when drain closes. Its execution context remains live
// until the subsequent workflow and dependency phases complete.
func (a *App) UseIngress(name string, component lifecycle.DrainingComponent) error {
	return a.useDraining(name, component, true)
}

// UseDependency registers an execution service that drains after workflow
// workers stop and before ordinary managed dependencies are released.
func (a *App) UseDependency(name string, component lifecycle.DrainingComponent) error {
	return a.useDraining(name, component, false)
}

func (a *App) useDraining(name string, component lifecycle.DrainingComponent, ingress bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.started || a.closed || name == "" || component == nil {
		return errors.New("stepharbor: valid draining component required before Start")
	}
	key := "extension:" + name
	if a.registered[key] {
		return fmt.Errorf("stepharbor: duplicate component %q", name)
	}
	drain := a.dependencyDrain
	if ingress {
		drain = a.ingressDrain
	}
	stopped := make(chan struct{})
	err := a.engine.Use(engine.WithComponent(key, func(ctx context.Context) (lifecycle.Runner, func(), error) {
		run, cleanup, err := component(ctx, drain)
		if err != nil || run == nil {
			return run, cleanup, err
		}
		return func(ctx context.Context) error {
			defer close(stopped)
			return run(ctx)
		}, cleanup, nil
	}))
	if err != nil {
		return err
	}
	a.registered[key] = true
	if ingress {
		a.ingressDone = append(a.ingressDone, stopped)
	} else {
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
