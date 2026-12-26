package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"time"

	"backend-mastery/labs/15-observability/internal/lab"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

var (
	propagator   = propagation.TraceContext{}
	errQueueFull = errors.New("queue full")
	all          []*service
)

// service has everything that a service in a process of its own would have.
type service struct {
	url      string
	mux      *http.ServeMux
	log      *slog.Logger
	provider *sdktrace.TracerProvider
	tracer   trace.Tracer
	http     *http.Client
	stop     func()

	served, called *prometheus.HistogramVec
	inFlight       prometheus.Gauge
	waiting, age   prometheus.Gauge
}

func newService(ctx context.Context, name string, port int, logger *slog.Logger) *service {
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	exp, err := otlptracegrpc.New(ctx, otlptracegrpc.WithEndpoint(lab.Collector), otlptracegrpc.WithInsecure())
	if err != nil {
		log.Fatal(err)
	}
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exp, sdktrace.WithBatchTimeout(time.Second)),
		sdktrace.WithResource(resource.NewSchemaless(attribute.String("service.name", name), attribute.String("service.instance.id", addr))))
	reg := prometheus.NewRegistry()
	histogram := func(name, help string, labels ...string) *prometheus.HistogramVec {
		h := prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: name, Help: help,
			Buckets: []float64{.01, .025, .05, .1, .2, .3, .5, 1, 2, 5}, NativeHistogramBucketFactor: 1.1, NativeHistogramMaxBucketNumber: 100}, labels)
		reg.MustRegister(h)
		return h
	}
	gauge := func(name, help string) prometheus.Gauge {
		return prometheus.NewGauge(prometheus.GaugeOpts{Name: name, Help: help})
	}
	s := &service{
		url: "http://" + addr, mux: http.NewServeMux(), provider: tp, tracer: tp.Tracer("shoplab"),
		log:      logger.With("service", name, "instance", addr),
		http:     &http.Client{Transport: otelhttp.NewTransport(http.DefaultTransport, otelhttp.WithTracerProvider(tp), otelhttp.WithPropagators(propagator))},
		served:   histogram("shop_request_duration_seconds", "Requests that this service has answered.", "route", "outcome"),
		called:   histogram("shop_call_duration_seconds", "Calls to other services, each attempt.", "target", "outcome"),
		inFlight: gauge("shop_requests_in_flight", "Requests in progress."),
		waiting:  gauge("shop_queue_messages", "Messages that wait."),
		age:      gauge("shop_queue_age_seconds", "How long the last message had waited."),
	}
	reg.MustRegister(s.inFlight, collectors.NewGoCollector())
	if name == "mailer" {
		reg.MustRegister(s.waiting, s.age)
	}
	s.mux.Handle("GET /metrics", promhttp.HandlerFor(reg, promhttp.HandlerOpts{EnableOpenMetrics: true}))
	s.stop = lab.Serve(addr, s.mux)
	all = append(all, s)
	return s
}

func (s *service) close() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s.provider.Shutdown(ctx) // otherwise the last spans are lost
	s.stop()
}

// handle adds a route with a span, a metric and one log line per request.
func (s *service) handle(pattern string, f func(context.Context, *http.Request) error) {
	s.served.WithLabelValues(pattern, "ok") // so that both exist from the start
	s.served.WithLabelValues(pattern, "error")
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		began := time.Now()
		s.inFlight.Inc()
		defer s.inFlight.Dec()
		outcome, status := "ok", http.StatusOK
		err := f(r.Context(), r)
		if err != nil {
			outcome, status = "error", http.StatusInternalServerError
			w.WriteHeader(status)
		}
		took := time.Since(began)
		observe(r.Context(), s.served.WithLabelValues(pattern, outcome), took)
		s.log.LogAttrs(r.Context(), slog.LevelInfo, "request", slog.String("route", pattern), slog.Int("status", status), slog.Int64("ms", took.Milliseconds()),
			slog.String("order", r.Header.Get("X-Order")), slog.String("client", r.Header.Get("X-Client")), traceID(r.Context()))
	})
	s.mux.Handle(pattern, otelhttp.NewHandler(h, pattern, otelhttp.WithTracerProvider(s.provider), otelhttp.WithPropagators(propagator)))
}

// observe remembers the trace of the request as an example (exemplar) of its bucket.
func observe(ctx context.Context, o prometheus.Observer, d time.Duration) {
	if sc := trace.SpanContextFromContext(ctx); sc.IsSampled() {
		o.(prometheus.ExemplarObserver).ObserveWithExemplar(d.Seconds(), prometheus.Labels{"trace_id": sc.TraceID().String()})
		return
	}
	o.Observe(d.Seconds())
}

func traceID(ctx context.Context) slog.Attr {
	return slog.String("trace_id", trace.SpanContextFromContext(ctx).TraceID().String())
}

// call sends one request to another service, and passes on what the shopper wanted.
func (s *service) call(ctx context.Context, target, url string, h http.Header) error {
	began := time.Now()
	req, err := http.NewRequestWithContext(ctx, "POST", url, nil)
	if err != nil {
		return err
	}
	for _, k := range []string{"X-Order", "X-Items", "X-Client", "X-Attempt"} {
		if v := h.Get(k); v != "" {
			req.Header.Set(k, v)
		}
	}
	resp, err := s.http.Do(req)
	outcome := "ok"
	if err == nil {
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode >= 500 {
			err = fmt.Errorf("%s answered %d", target, resp.StatusCode)
		}
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		outcome = "timeout"
	case err != nil:
		outcome = "error"
	}
	observe(ctx, s.called.WithLabelValues(target, outcome), time.Since(began))
	return err
}

// work is a span that takes about d.
func (s *service) work(ctx context.Context, name string, d time.Duration) error {
	ctx, span := s.tracer.Start(ctx, name)
	defer span.End()
	select {
	case <-time.After(d*7/10 + time.Duration(rand.ExpFloat64()*0.3*float64(d))):
		return nil
	case <-ctx.Done():
		span.SetStatus(codes.Error, ctx.Err().Error())
		return ctx.Err()
	}
}
