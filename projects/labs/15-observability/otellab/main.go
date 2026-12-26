// Command otellab shows four ways in which the OpenTelemetry SDK for Go loses or falsifies
// data without an error: a queue that is full, an end without Shutdown, buckets for
// milliseconds that get seconds, and a limit for the number of series.
//
//	go run ./15-observability/otellab      # 25 s, no server needed
package main

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"sync"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// slowExporter counts what arrives. Each batch takes some time, like a call to a collector.
type slowExporter struct {
	mu    sync.Mutex
	n     int
	delay time.Duration
}

func (e *slowExporter) ExportSpans(ctx context.Context, s []sdktrace.ReadOnlySpan) error {
	select {
	case <-time.After(e.delay):
	case <-ctx.Done():
		return ctx.Err()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.n += len(s)
	return nil
}
func (e *slowExporter) Shutdown(context.Context) error { return nil }
func (e *slowExporter) count() int                     { e.mu.Lock(); defer e.mu.Unlock(); return e.n }

// selfReport loses spans and asks the SDK's experimental metrics about itself how many.
func selfReport(ctx context.Context) (reported int64, lost int) {
	os.Setenv("OTEL_GO_X_OBSERVABILITY", "true")
	defer os.Unsetenv("OTEL_GO_X_OBSERVABILITY")
	reader := sdkmetric.NewManualReader()
	otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))
	e := &slowExporter{delay: 200 * time.Millisecond}
	tp := sdktrace.NewTracerProvider(sdktrace.WithBatcher(e))
	for range 5000 {
		_, s := tp.Tracer("x").Start(ctx, "work")
		s.End()
	}
	tp.Shutdown(ctx)
	var rm metricdata.ResourceMetrics
	reader.Collect(ctx, &rm)
	for _, scope := range rm.ScopeMetrics {
		for _, m := range scope.Metrics {
			if m.Name != "otel.sdk.processor.span.processed" {
				continue
			}
			for _, p := range m.Data.(metricdata.Sum[int64]).DataPoints {
				if v, ok := p.Attributes.Value("error.type"); ok && v.AsString() == "queue_full" {
					reported += p.Value
				}
			}
		}
	}
	return reported, 5000 - e.count()
}

func main() {
	ctx := context.Background()

	fmt.Println("1. 20,000 spans within 2 seconds. The queue holds 2,048 and a batch 512 (the defaults)")
	fmt.Printf("   %-26s %10s %10s\n", "a batch takes", "arrived", "lost")
	type try struct {
		delay time.Duration
		opts  []sdktrace.BatchSpanProcessorOption
		note  string
	}
	var wg sync.WaitGroup
	tries := []try{{5 * time.Millisecond, nil, ""}, {100 * time.Millisecond, nil, ""}, {500 * time.Millisecond, nil, ""},
		{500 * time.Millisecond, []sdktrace.BatchSpanProcessorOption{sdktrace.WithMaxQueueSize(20_000)}, ", queue 20,000"},
		{500 * time.Millisecond, []sdktrace.BatchSpanProcessorOption{sdktrace.WithBlocking()}, ", WithBlocking"}}
	lines := make([]string, len(tries))
	for i, t := range tries {
		wg.Go(func() {
			e := &slowExporter{delay: t.delay}
			tp := sdktrace.NewTracerProvider(sdktrace.WithBatcher(e, t.opts...))
			tr := tp.Tracer("x")
			began := time.Now()
			for range 200 {
				for range 100 {
					_, s := tr.Start(ctx, "work")
					s.End()
				}
				time.Sleep(10 * time.Millisecond)
			}
			took := time.Since(began)
			c, cancel := context.WithTimeout(ctx, 25*time.Second)
			defer cancel()
			tp.Shutdown(c)
			lines[i] = fmt.Sprintf("   %-26s %10d %10d", t.delay.String()+t.note, e.count(), 20_000-e.count())
			if took > 4*time.Second {
				lines[i] += fmt.Sprintf("   but the work took %.0f s", took.Seconds())
			}
		})
	}
	wg.Wait()
	for _, l := range lines {
		fmt.Println(l)
	}

	seen, lost := selfReport(ctx)
	fmt.Printf("\n   5,000 spans at once, a batch takes 200ms: %d lost. With OTEL_GO_X_OBSERVABILITY=true, the SDK says: queue_full %d\n", lost, seen)

	fmt.Println("\n2. A program makes 300 spans in one second and ends")
	for _, shutdown := range []bool{false, true} {
		e := &slowExporter{delay: 5 * time.Millisecond}
		tp := sdktrace.NewTracerProvider(sdktrace.WithBatcher(e))
		for range 300 {
			_, s := tp.Tracer("x").Start(ctx, "work")
			s.End()
			time.Sleep(3 * time.Millisecond)
		}
		name := "without Shutdown (os.Exit, log.Fatal, a panic, SIGKILL)"
		if shutdown {
			name = "with Shutdown"
			tp.Shutdown(ctx)
		}
		fmt.Printf("   %-58s %4d of 300 arrived\n", name, e.count())
	}

	fmt.Println("\n3. A histogram in seconds. All requests take 20 to 300 ms")
	fmt.Printf("   %-40s %10s %10s\n", "", "p50", "p99")
	r := rand.New(rand.NewPCG(1, 20))
	seconds := func(opts ...metric.Float64HistogramOption) metricdata.HistogramDataPoint[float64] {
		reader := sdkmetric.NewManualReader()
		mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
		h, err := mp.Meter("x").Float64Histogram("request.duration", append(opts, metric.WithUnit("s"))...)
		if err != nil {
			panic(err)
		}
		for range 100_000 {
			h.Record(ctx, 0.020+0.280*r.Float64())
		}
		var rm metricdata.ResourceMetrics
		reader.Collect(ctx, &rm)
		return rm.ScopeMetrics[0].Metrics[0].Data.(metricdata.Histogram[float64]).DataPoints[0]
	}
	fmt.Printf("   %-40s %7.0f ms %7.0f ms\n", "the truth", 160.0, 297.2)
	p := seconds()
	fmt.Printf("   %-40s %7.0f ms %7.0f ms   (first bounds: %v)\n", "without bounds", quantile(p, .5)*1000, quantile(p, .99)*1000, p.Bounds[:4])
	p = seconds(metric.WithExplicitBucketBoundaries(.005, .01, .025, .05, .075, .1, .25, .5, .75, 1, 2.5, 5, 7.5, 10))
	fmt.Printf("   %-40s %7.0f ms %7.0f ms\n", "with the bounds of the HTTP convention", quantile(p, .5)*1000, quantile(p, .99)*1000)

	fmt.Println("\n4. A counter with an attribute that has 10,000 different values, once each")
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	c, _ := mp.Meter("x").Int64Counter("orders")
	for i := range 10_000 {
		c.Add(ctx, 1, metric.WithAttributes(attribute.Int("customer", i)))
	}
	var rm metricdata.ResourceMetrics
	reader.Collect(ctx, &rm)
	points := rm.ScopeMetrics[0].Metrics[0].Data.(metricdata.Sum[int64]).DataPoints
	for _, p := range points {
		if v, ok := p.Attributes.Value("otel.metric.overflow"); ok && v.AsBool() {
			fmt.Printf("   %d series are left. One of them is called otel.metric.overflow=true and counts %d orders\n", len(points), p.Value)
		}
	}
}

func quantile(p metricdata.HistogramDataPoint[float64], q float64) float64 {
	rank, lower := q*float64(p.Count), 0.0
	for i, c := range p.BucketCounts {
		if i == len(p.Bounds) {
			return lower
		}
		if rank <= float64(c) && c > 0 {
			return lower + (p.Bounds[i]-lower)*rank/float64(c)
		}
		rank -= float64(c)
		lower = p.Bounds[i]
	}
	return lower
}
