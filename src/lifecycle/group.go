// Package lifecycle manages startup, joining and reverse-order cleanup of services.
package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

type Runner func(context.Context) error
type Component func(context.Context) (Runner, func(), error)

// DrainingComponent uses the same lifecycle runner, with a separate signal
// to stop admission without canceling in-flight work.
type DrainingComponent func(context.Context, <-chan struct{}) (Runner, func(), error)

type Group struct {
	mu      sync.Mutex
	items   []namedComponent
	started bool
}

type namedComponent struct {
	name string
	open Component
}

func (g *Group) Add(name string, open Component) error {
	if name == "" || open == nil {
		return errors.New("lifecycle: component name and opener are required")
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.started {
		return errors.New("lifecycle: cannot add component after Run")
	}
	for _, item := range g.items {
		if item.name == name {
			return fmt.Errorf("lifecycle: duplicate component %q", name)
		}
	}
	g.items = append(g.items, namedComponent{name: name, open: open})
	return nil
}

// AddService adapts an already constructed context-driven service. close runs
// after the service has stopped and joined.
func (g *Group) AddService(name string, run func(context.Context), close func()) error {
	if run == nil {
		return errors.New("lifecycle: service runner is required")
	}
	return g.Add(name, func(context.Context) (Runner, func(), error) {
		return func(ctx context.Context) error { run(ctx); return nil }, close, nil
	})
}

// Run opens components in declaration order, starts their services together,
// joins all services on cancellation, then closes components in reverse order.
func (g *Group) Run(ctx context.Context) error {
	if ctx == nil {
		return errors.New("lifecycle: context is required")
	}
	if err := ctx.Err(); err != nil {
		return nil
	}
	g.mu.Lock()
	if g.started {
		g.mu.Unlock()
		return errors.New("lifecycle: Run may only be called once")
	}
	g.started = true
	items := append([]namedComponent(nil), g.items...)
	g.mu.Unlock()

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	runners := make([]Runner, 0, len(items))
	var closers []func()
	closeAll := func() {
		for i := len(closers) - 1; i >= 0; i-- {
			closers[i]()
		}
	}
	for _, item := range items {
		run, close, err := item.open(runCtx)
		if err != nil {
			cancel()
			if close != nil {
				close()
			}
			closeAll()
			return fmt.Errorf("lifecycle: start %s: %w", item.name, err)
		}
		if close != nil {
			closers = append(closers, close)
		}
		if run == nil {
			cancel()
			closeAll()
			return fmt.Errorf("lifecycle: component %s returned no runner", item.name)
		}
		runners = append(runners, run)
	}
	defer closeAll()
	if len(runners) == 0 {
		return nil
	}
	errs := make(chan error, len(runners))
	for _, run := range runners {
		go func(run Runner) { errs <- run(runCtx) }(run)
	}
	remaining := len(runners)
	var first error
	for remaining > 0 {
		select {
		case <-ctx.Done():
			cancel()
			for remaining > 0 {
				if err := <-errs; err != nil && !errors.Is(err, context.Canceled) && first == nil {
					first = err
				}
				remaining--
			}
			return first
		case err := <-errs:
			remaining--
			if err != nil && !errors.Is(err, context.Canceled) && first == nil {
				first = err
				cancel()
			}
		}
	}
	return first
}

// Managed is implemented by components whose Start allocates resources and
// whose Close joins/releases them.
type Managed interface {
	Start(context.Context) error
	Close()
}

func Manage(component Managed) Component {
	return func(ctx context.Context) (Runner, func(), error) {
		if component == nil {
			return nil, nil, errors.New("lifecycle: managed component is nil")
		}
		if err := component.Start(ctx); err != nil {
			return nil, nil, err
		}
		return func(ctx context.Context) error { <-ctx.Done(); return nil }, component.Close, nil
	}
}
