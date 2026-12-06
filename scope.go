package stepharbor

import (
	"context"
	"errors"

	"stepharbor/src/search"
	"stepharbor/src/workflow"
)

// WithApp owns a scoped application lifetime, including cleanup on setup,
// startup or body failure. The body explicitly binds before starting workers,
// so registration remains deterministic and no implicit per-job worker exists.
// Long-running services may continue to use Open, Start and Close directly.
func WithApp(ctx context.Context, cfg Config, body func(*App) error) (err error) {
	if body == nil {
		return errors.New("stepharbor: application body is required")
	}
	app, err := Open(ctx, cfg)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, app.Close()) }()
	return body(app)
}

// RunTask is the scoped one-shot entry point for a single durable function.
// Reuse a bound task for repeated submissions or a long-running service.
// The caller still supplies a stable version, logical ID and storage.
func RunTask[Q, R any](ctx context.Context, cfg Config, name, version, id string, input Q, fn func(context.Context, Q) (R, error)) (result R, err error) {
	err = WithApp(ctx, cfg, func(app *App) error {
		h, err := BindTask(app, name, version, fn)
		if err != nil {
			return err
		}
		if err := app.Start(ctx); err != nil {
			return err
		}
		result, err = h.Run(ctx, id, input)
		return err
	})
	return result, err
}

// RunFlow executes an already validated plan in a scoped application. Keep
// a bound handle instead for a service accepting many requests.
func RunFlow[S, R any](ctx context.Context, cfg Config, plan *workflow.Plan[S, R], id string, input S) (result R, err error) {
	err = WithApp(ctx, cfg, func(app *App) error {
		h, err := Bind(app, plan)
		if err != nil {
			return err
		}
		if err := app.Start(ctx); err != nil {
			return err
		}
		result, err = h.Run(ctx, id, input)
		return err
	})
	return result, err
}

// RunSearch executes a bounded iterative computation in a scoped runtime.
func RunSearch[S, C, R any](ctx context.Context, cfg Config, name, version string, limits search.Limits, strategy search.Strategy[S, C, R], child *workflow.Plan[C, R], id string, input S) (result search.State[S, C], err error) {
	err = WithApp(ctx, cfg, func(app *App) error {
		h, err := BindSearch(app, name, version, limits, strategy, child)
		if err != nil {
			return err
		}
		if err := app.Start(ctx); err != nil {
			return err
		}
		result, err = h.Run(ctx, id, input)
		return err
	})
	return result, err
}
