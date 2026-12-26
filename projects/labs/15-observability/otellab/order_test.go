package main

import (
	"context"
	"errors"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

// Instrumentation is code. If nobody tests it, you find out during an incident that it lies.
func TestPlaceOrderSpan(t *testing.T) {
	for _, c := range []struct {
		name    string
		err     error
		outcome string
		status  codes.Code
	}{
		{"ok", nil, "ok", codes.Unset},
		{"declined is not an error of the service", errDeclined, "declined", codes.Unset},
		{"bank unreachable", errors.New("connection refused"), "failed", codes.Error},
	} {
		t.Run(c.name, func(t *testing.T) {
			rec := tracetest.NewSpanRecorder()
			tr := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec)).Tracer("test")
			var seen trace.SpanContext
			o := &orders{tracer: tr, charge: func(ctx context.Context, _ int) error {
				seen = trace.SpanContextFromContext(ctx)
				return c.err
			}}
			o.place(context.Background(), 3, 1250)

			spans := rec.Ended()
			if len(spans) != 1 {
				t.Fatalf("%d spans have ended, want 1 (is an End missing?)", len(spans))
			}
			s := spans[0]
			if s.Status().Code != c.status {
				t.Errorf("status %v, want %v", s.Status().Code, c.status)
			}
			if got := attribute.NewSet(s.Attributes()...); value(got, "order.outcome") != c.outcome {
				t.Errorf("outcome %q, want %q", value(got, "order.outcome"), c.outcome)
			}
			if seen.SpanID() != s.SpanContext().SpanID() {
				t.Error("the bank got a context without our span, so its spans would be in the wrong place")
			}
		})
	}
}

func value(s attribute.Set, k attribute.Key) string { v, _ := s.Value(k); return v.AsString() }
