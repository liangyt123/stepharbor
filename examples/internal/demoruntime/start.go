package demoruntime

import (
	"context"

	"github.com/liangyt123/stepharbor"
)

// BindAndStart owns startup failure cleanup after Open succeeds. The caller
// still owns any database, remote provider, and successful App lifetime.
// Binding must complete before starting workers.
func BindAndStart[H any](ctx context.Context, app *stepharbor.App, bind func(*stepharbor.App) (H, error)) (H, error) {
	handle, err := bind(app)
	if err == nil {
		err = app.Start(ctx)
	}
	if err != nil {
		_ = app.Close()
		var zero H
		return zero, err
	}
	return handle, nil
}
