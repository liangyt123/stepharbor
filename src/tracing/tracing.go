// Package tracing defines provider-neutral span and persisted context adapters.
package tracing

import "context"

type Carrier struct {
	TraceParent string
	TraceState  string
}

type Tracer interface {
	Start(context.Context, string) (context.Context, func(error))
}

type Propagator interface {
	Inject(context.Context) Carrier
	Extract(context.Context, Carrier) context.Context
}

func Start(ctx context.Context, tracer Tracer, name string) (context.Context, func(error)) {
	if tracer == nil {
		return ctx, func(error) {}
	}
	child, end := tracer.Start(ctx, name)
	if child == nil {
		child = ctx
	}
	if end == nil {
		end = func(error) {}
	}
	return child, end
}
