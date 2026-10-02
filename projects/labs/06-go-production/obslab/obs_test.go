// obslab: what instrumentation costs per request, and what cardinality costs in
// memory.
//
//	go test -bench . -benchmem ./06-go-production/obslab
package obslab

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

// ------------------------------------------------------------------- slog cost

var (
	jsonLog  = slog.New(slog.NewJSONHandler(io.Discard, nil))
	textLog  = slog.New(slog.NewTextHandler(io.Discard, nil))
	warnOnly = slog.New(slog.NewJSONHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelWarn}))
	withLog  = jsonLog.With("service", "orders", "version", "1.4.2", "region", "eu-west-1")
)

type bigValue struct {
	ID    string
	Items []string
	Meta  map[string]string
}

var big = bigValue{ID: "o-1", Items: []string{"a", "b", "c"}, Meta: map[string]string{"k": "v"}}

func BenchmarkSlogJSON(b *testing.B) {
	for b.Loop() {
		jsonLog.Info("request complete", "method", "GET", "path", "/orders", "status", 200, "ms", 12)
	}
}

func BenchmarkSlogText(b *testing.B) {
	for b.Loop() {
		textLog.Info("request complete", "method", "GET", "path", "/orders", "status", 200, "ms", 12)
	}
}

// BenchmarkSlogLogAttrs uses the typed, allocation-free form.
func BenchmarkSlogLogAttrs(b *testing.B) {
	ctx := context.Background()
	for b.Loop() {
		jsonLog.LogAttrs(ctx, slog.LevelInfo, "request complete",
			slog.String("method", "GET"), slog.String("path", "/orders"),
			slog.Int("status", 200), slog.Int("ms", 12))
	}
}

// BenchmarkSlogDisabled is the cost of a log call that does not log: the
// argument evaluation still happens.
func BenchmarkSlogDisabled(b *testing.B) {
	for b.Loop() {
		warnOnly.Info("request complete", "method", "GET", "path", "/orders", "status", 200, "ms", 12)
	}
}

// BenchmarkSlogDisabledWithEnabledCheck is the same call guarded properly.
func BenchmarkSlogDisabledWithEnabledCheck(b *testing.B) {
	ctx := context.Background()
	for b.Loop() {
		if warnOnly.Enabled(ctx, slog.LevelInfo) {
			warnOnly.Info("request complete", "method", "GET", "path", "/orders", "status", 200, "ms", 12)
		}
	}
}

// BenchmarkSlogDisabledExpensiveArg shows why Enabled matters: the argument is
// built whether or not it is logged.
func BenchmarkSlogDisabledExpensiveArg(b *testing.B) {
	for b.Loop() {
		warnOnly.Info("request complete", "order", fmt.Sprintf("%+v", big))
	}
}

// BenchmarkSlogWithPrebound binds the constant fields once, as a service should.
func BenchmarkSlogWithPrebound(b *testing.B) {
	for b.Loop() {
		withLog.Info("request complete", "method", "GET", "path", "/orders", "status", 200, "ms", 12)
	}
}

// BenchmarkSlogInlineConstants repeats them on every call instead.
func BenchmarkSlogInlineConstants(b *testing.B) {
	for b.Loop() {
		jsonLog.Info("request complete",
			"service", "orders", "version", "1.4.2", "region", "eu-west-1",
			"method", "GET", "path", "/orders", "status", 200, "ms", 12)
	}
}

// BenchmarkSlogAnyStruct is the common accident: handing slog a struct.
func BenchmarkSlogAnyStruct(b *testing.B) {
	for b.Loop() {
		jsonLog.Info("request complete", "order", big)
	}
}

// --------------------------------------------------------------- span cost

func tracerWith(sampler sdktrace.Sampler) (trace.Tracer, func()) {
	tp := sdktrace.NewTracerProvider(sdktrace.WithSampler(sampler))
	otel.SetTracerProvider(tp)
	return tp.Tracer("obslab"), func() { _ = tp.Shutdown(context.Background()) }
}

func BenchmarkSpanAlwaysSample(b *testing.B) {
	tr, stop := tracerWith(sdktrace.AlwaysSample())
	defer stop()
	ctx := context.Background()
	for b.Loop() {
		_, span := tr.Start(ctx, "handler")
		span.SetAttributes(attribute.String("method", "GET"), attribute.Int("status", 200))
		span.End()
	}
}

func BenchmarkSpanNeverSample(b *testing.B) {
	tr, stop := tracerWith(sdktrace.NeverSample())
	defer stop()
	ctx := context.Background()
	for b.Loop() {
		_, span := tr.Start(ctx, "handler")
		span.SetAttributes(attribute.String("method", "GET"), attribute.Int("status", 200))
		span.End()
	}
}

func BenchmarkSpanRatio1Percent(b *testing.B) {
	tr, stop := tracerWith(sdktrace.TraceIDRatioBased(0.01))
	defer stop()
	ctx := context.Background()
	for b.Loop() {
		_, span := tr.Start(ctx, "handler")
		span.SetAttributes(attribute.String("method", "GET"), attribute.Int("status", 200))
		span.End()
	}
}

// BenchmarkSpanNested is a realistic request: one server span and three child
// spans for the dependencies it calls.
func BenchmarkSpanNested(b *testing.B) {
	tr, stop := tracerWith(sdktrace.AlwaysSample())
	defer stop()
	root := context.Background()
	for b.Loop() {
		ctx, server := tr.Start(root, "GET /orders")
		for i := 0; i < 3; i++ {
			_, child := tr.Start(ctx, "db.query")
			child.SetAttributes(attribute.String("table", "orders"))
			child.End()
		}
		server.End()
	}
}

// ----------------------------------------------------- the full baseline cost

// BenchmarkFullBaseline is one request's instrumentation: a span, three child
// spans, one log line, and three counter increments.
func BenchmarkFullBaseline(b *testing.B) {
	tr, stop := tracerWith(sdktrace.TraceIDRatioBased(0.01))
	defer stop()
	root := context.Background()
	m := newMetrics()
	for b.Loop() {
		ctx, server := tr.Start(root, "GET /orders")
		for i := 0; i < 3; i++ {
			_, child := tr.Start(ctx, "db.query")
			child.End()
		}
		m.observe("GET", "/orders", 200, 12*time.Millisecond)
		withLog.LogAttrs(ctx, slog.LevelInfo, "request complete",
			slog.String("method", "GET"), slog.String("path", "/orders"),
			slog.Int("status", 200), slog.Int64("ms", 12))
		server.End()
	}
}
