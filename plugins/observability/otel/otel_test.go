package otel

import (
	"context"
	"errors"
	"testing"

	"github.com/liangyt123/stepharbor/src/tracing"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"
)

type captureSpan struct {
	trace.Span
	status      codes.Code
	description string
	ended       int
}

func (s *captureSpan) SetStatus(code codes.Code, description string) {
	s.status, s.description = code, description
}

func (s *captureSpan) End(...trace.SpanEndOption) { s.ended++ }

type captureTracer struct {
	trace.Tracer
	span *captureSpan
}

func (t captureTracer) Start(ctx context.Context, name string, opts ...trace.SpanStartOption) (context.Context, trace.Span) {
	ctx, inner := t.Tracer.Start(ctx, name, opts...)
	t.span.Span = inner
	return trace.ContextWithSpan(ctx, t.span), t.span
}

func TestTracer(t *testing.T) {
	if NewTracer(nil) != nil {
		t.Fatal("nil tracer should disable tracing")
	}
	for _, fail := range []bool{false, true} {
		span := &captureSpan{}
		adapter := NewTracer(captureTracer{Tracer: noop.NewTracerProvider().Tracer("test"), span: span})
		ctx, end := tracing.Start(context.Background(), adapter, "workflow/test")
		if trace.SpanFromContext(ctx) != span {
			t.Fatal("span not attached to context")
		}
		var err error
		if fail {
			err = errors.New("private business data")
		}
		end(err)
		if span.ended != 1 {
			t.Fatalf("span ended %d times", span.ended)
		}
		if fail && (span.status != codes.Error || span.description != "execution failed") {
			t.Fatal("failure status missing or not redacted")
		}
		if !fail && span.status != codes.Unset {
			t.Fatal("unexpected success status")
		}
	}
}

func TestPropagator(t *testing.T) {
	p := Propagator{}
	base := context.Background()
	if got := p.Inject(base); got != (tracing.Carrier{}) {
		t.Fatalf("empty context produced %+v", got)
	}
	carrier := tracing.Carrier{TraceParent: "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01", TraceState: "vendor=example"}
	ctx := p.Extract(base, carrier)
	sc := trace.SpanContextFromContext(ctx)
	if !sc.IsValid() || !sc.IsRemote() || !sc.IsSampled() {
		t.Fatal("invalid extracted parent")
	}
	if got := p.Inject(ctx); got != carrier {
		t.Fatalf("round trip = %+v, want %+v", got, carrier)
	}
	if trace.SpanContextFromContext(p.Extract(base, tracing.Carrier{TraceParent: "invalid"})).IsValid() {
		t.Fatal("invalid trace parent accepted")
	}
}
