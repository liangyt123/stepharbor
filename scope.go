package stepharbor

import (
	"context"
	"errors"

	"github.com/liangyt123/stepharbor/src/orchestration"
	"github.com/liangyt123/stepharbor/src/search"
	"github.com/liangyt123/stepharbor/src/workflow"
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

// runScoped is the single lifecycle path for one-shot execution.
func runScoped[Q, R any](ctx context.Context, cfg Config, bind func(*App) (*Handle[Q, R], error), id string, input Q) (result R, err error) {
	err = WithApp(ctx, cfg, func(app *App) error {
		h, err := bind(app)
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

// RunTask executes one durable function with scoped application ownership.
// Reuse a bound handle for long-running services.
func RunTask[Q, R any](ctx context.Context, cfg Config, name, version, id string, input Q, fn func(context.Context, Q) (R, error)) (R, error) {
	return runScoped(ctx, cfg, func(app *App) (*Handle[Q, R], error) {
		return BindTask(app, name, version, fn)
	}, id, input)
}

// RunFlow executes an already validated plan in a scoped application.
func RunFlow[S, R any](ctx context.Context, cfg Config, plan *workflow.Plan[S, R], id string, input S) (R, error) {
	return runScoped(ctx, cfg, func(app *App) (*Handle[S, R], error) {
		return Bind(app, plan)
	}, id, input)
}

// RunSearch executes a bounded iterative computation in a scoped runtime.
func RunSearch[S, C, R any](ctx context.Context, cfg Config, name, version string, limits search.Limits, strategy search.Strategy[S, C, R], child *workflow.Plan[C, R], id string, input S) (search.State[S, C], error) {
	return runScoped(ctx, cfg, func(app *App) (*Handle[S, search.State[S, C]], error) {
		return BindSearch(app, name, version, limits, strategy, child)
	}, id, input)
}

// RunTree executes a recursive computation using the same scoped lifecycle as
// RunFlow and RunSearch. The builder receives the application's join reader.
func RunTree[S, R, C, V any](ctx context.Context, cfg Config, build func(orchestration.SpawnBackend) (*workflow.Plan[S, R], *workflow.Plan[C, V], error), id string, input S) (R, error) {
	return runScoped(ctx, cfg, func(app *App) (*Handle[S, R], error) {
		return BindTree(app, build)
	}, id, input)
}
