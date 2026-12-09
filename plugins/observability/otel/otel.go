// Package otel adapts caller-owned OpenTelemetry tracing to StepHarbor.
package otel

import (
	"context"

	"github.com/liangyt123/stepharbor/src/tracing"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

type tracer struct {
	inner trace.Tracer
}

// NewTracer uses the caller's tracer without installing a global provider or
// exporter. A nil tracer disables tracing. Sampling and shutdown are caller-owned.
func NewTracer(inner trace.Tracer) tracing.Tracer {
	if inner == nil {
		return nil
	}
	return tracer{inner: inner}
}

func (t tracer) Start(ctx context.Context, name string) (context.Context, func(error)) {
	ctx, span := t.inner.Start(ctx, name)
	return ctx, func(err error) {
		if err != nil {
			// Raw errors can include business data or credentials.
			span.SetStatus(codes.Error, "execution failed")
		}
		span.End()
	}
}

// Propagator carries only W3C traceparent and tracestate, never baggage.
// Its zero value is ready to use. Invalid incoming context is ignored by OTel.
type Propagator struct{}

var _ tracing.Propagator = Propagator{}

func (Propagator) Inject(ctx context.Context) tracing.Carrier {
	c := propagation.MapCarrier{}
	propagation.TraceContext{}.Inject(ctx, c)
	return tracing.Carrier{TraceParent: c.Get("traceparent"), TraceState: c.Get("tracestate")}
}

func (Propagator) Extract(ctx context.Context, c tracing.Carrier) context.Context {
	return propagation.TraceContext{}.Extract(ctx, propagation.MapCarrier{
		"traceparent": c.TraceParent,
		"tracestate":  c.TraceState,
	})
}
