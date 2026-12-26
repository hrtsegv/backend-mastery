// Command tracelab follows one order through three services and a queue, and breaks the trace
// in six ways that all occur in real code. The services run in this process, but speak real
// HTTP with each other. The spans are not exported, but collected and drawn.
//
//	go run ./15-observability/tracelab      # 3 s, no server needed
package main

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

type variant struct {
	name          string
	plainClient   bool // the call to payments uses http.DefaultClient
	noContext     bool // the call to stock uses http.NewRequest without the context
	receipt       string
	queueHeaders  bool
	link          bool
	stripHeaders  bool // a proxy between shop and orders passes on only the headers that it knows
	showWaterfall bool
}

type message struct {
	body    string
	headers propagation.MapCarrier
}

func main() {
	all := []variant{
		{name: "everything right", receipt: "without cancel", queueHeaders: true, showWaterfall: true},
		{name: "a client without instrumentation", plainClient: true, receipt: "without cancel", queueHeaders: true},
		{name: "http.NewRequest instead of …WithContext", noContext: true, receipt: "without cancel", queueHeaders: true},
		{name: "a proxy that drops unknown headers", stripHeaders: true, receipt: "without cancel", queueHeaders: true},
		{name: "go receipt(context.Background())", receipt: "background", queueHeaders: true},
		{name: "go receipt(r.Context())", receipt: "request", queueHeaders: true},
		{name: "a message without headers", receipt: "without cancel"},
		{name: "a message with a link instead of a parent", receipt: "without cancel", queueHeaders: true, link: true},
	}
	fmt.Printf("%-44s %7s %7s   %s\n", "One order", "traces", "spans", "spans in the trace of the customer")
	var first []sdktrace.ReadOnlySpan
	for _, v := range all {
		spans := run(v)
		if v.showWaterfall {
			first = spans
		}
		ids := map[trace.TraceID]int{}
		var customer trace.TraceID
		note := ""
		for _, s := range spans {
			ids[s.SpanContext().TraceID()]++
			if s.Name() == "shop POST /buy" {
				customer = s.SpanContext().TraceID()
			}
			if s.Status().Code == codes.Error {
				note = "   " + s.Name() + ": " + s.Status().Description
			}
			if len(s.Links()) > 0 {
				note = "   and a link from the other trace"
			}
		}
		fmt.Printf("%-44s %7d %7d   %d%s\n", v.name, len(ids), len(spans), ids[customer], note)
	}
	fmt.Println("\nThe first one as a waterfall. * marks the critical path: what the customer waited for")
	waterfall(os.Stdout, first)
}

func run(v variant) []sdktrace.ReadOnlySpan {
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	defer tp.Shutdown(context.Background())
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.TraceContext{})
	tr := tp.Tracer("tracelab")
	client := &http.Client{Transport: otelhttp.NewTransport(http.DefaultTransport, otelhttp.WithSpanNameFormatter(
		func(_ string, r *http.Request) string { return "call " + r.URL.Path }))}
	serve := func(name string, h http.HandlerFunc) *httptest.Server {
		return httptest.NewServer(otelhttp.NewHandler(h, name, otelhttp.WithSpanNameFormatter(func(name string, _ *http.Request) string { return name })))
	}
	step := func(ctx context.Context, name string, d time.Duration) error {
		_, span := tr.Start(ctx, name)
		defer span.End()
		select {
		case <-time.After(d):
			return nil
		case <-ctx.Done():
			span.SetStatus(codes.Error, ctx.Err().Error())
			return ctx.Err()
		}
	}
	call := func(ctx context.Context, c *http.Client, u string) {
		req, err := http.NewRequestWithContext(ctx, "POST", u, nil)
		if err != nil {
			panic(err)
		}
		resp, err := c.Do(req)
		if err != nil {
			panic(err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}

	queue := make(chan message, 1)
	var wg sync.WaitGroup
	wg.Go(func() { // the worker, in reality another process
		m := <-queue
		ctx, opts := context.Background(), []trace.SpanStartOption{trace.WithSpanKind(trace.SpanKindConsumer)}
		sent := otel.GetTextMapPropagator().Extract(ctx, m.headers)
		if v.link {
			opts = append(opts, trace.WithLinks(trace.LinkFromContext(sent)))
		} else {
			ctx = sent
		}
		ctx, span := tr.Start(ctx, "worker process order", opts...)
		step(ctx, "worker reserve parcel", 25*time.Millisecond)
		span.End()
	})

	stock := serve("stock POST /reserve", func(w http.ResponseWriter, r *http.Request) { step(r.Context(), "stock db", 30*time.Millisecond) })
	defer stock.Close()
	payments := serve("payments POST /charge", func(w http.ResponseWriter, r *http.Request) { step(r.Context(), "payments bank", 70*time.Millisecond) })
	defer payments.Close()
	orders := serve("orders POST /orders", func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		step(ctx, "orders db insert", 10*time.Millisecond)
		var both sync.WaitGroup // stock and payments at the same time
		both.Go(func() {
			c := ctx
			if v.noContext {
				c = context.Background() // http.NewRequest does the same
			}
			call(c, client, stock.URL+"/reserve")
		})
		both.Go(func() {
			c := client
			if v.plainClient {
				c = http.DefaultClient
			}
			call(ctx, c, payments.URL+"/charge")
		})
		both.Wait()
		m := message{headers: propagation.MapCarrier{}}
		pctx, span := tr.Start(ctx, "orders send message", trace.WithSpanKind(trace.SpanKindProducer), trace.WithAttributes(attribute.String("messaging.destination.name", "orders")))
		if v.queueHeaders {
			otel.GetTextMapPropagator().Inject(pctx, m.headers)
		}
		queue <- m
		span.End()
	})
	defer orders.Close()
	target := orders.URL
	if v.stripHeaders {
		proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			call(context.Background(), http.DefaultClient, orders.URL+r.URL.Path)
		}))
		defer proxy.Close()
		target = proxy.URL
	}
	shop := serve("shop POST /buy", func(w http.ResponseWriter, r *http.Request) {
		call(r.Context(), client, target+"/orders")
		ctx := r.Context()
		switch v.receipt {
		case "background":
			ctx = context.Background()
		case "without cancel":
			ctx = context.WithoutCancel(ctx)
		}
		wg.Go(func() { step(ctx, "shop write receipt", 40*time.Millisecond) }) // the customer does not wait for it
	})
	defer shop.Close()

	call(context.Background(), http.DefaultClient, shop.URL+"/buy")
	wg.Wait()
	time.Sleep(20 * time.Millisecond)
	return rec.Ended()
}

func waterfall(w io.Writer, spans []sdktrace.ReadOnlySpan) {
	children := map[trace.SpanID][]sdktrace.ReadOnlySpan{}
	var root sdktrace.ReadOnlySpan
	for _, s := range spans {
		if !s.Parent().IsValid() {
			root = s
		}
		children[s.Parent().SpanID()] = append(children[s.Parent().SpanID()], s)
	}
	// Backwards from the end: at each moment, the customer waits for the child that ended last.
	critical, self := map[trace.SpanID]bool{}, map[trace.SpanID]time.Duration{}
	var walk func(s sdktrace.ReadOnlySpan, until time.Time)
	walk = func(s sdktrace.ReadOnlySpan, until time.Time) {
		critical[s.SpanContext().SpanID()] = true
		kids := slices.Clone(children[s.SpanContext().SpanID()])
		slices.SortFunc(kids, func(a, b sdktrace.ReadOnlySpan) int { return b.EndTime().Compare(a.EndTime()) })
		for _, k := range kids {
			if k.EndTime().After(until) {
				continue // still running, or in parallel with one that ended later
			}
			self[s.SpanContext().SpanID()] += until.Sub(k.EndTime())
			walk(k, k.EndTime())
			until = k.StartTime()
		}
		self[s.SpanContext().SpanID()] += until.Sub(s.StartTime())
	}
	walk(root, root.EndTime())
	sum := time.Duration(0)
	fmt.Fprintf(w, "%-34s %8s %8s %12s\n", "", "start", "length", "waited here")
	var draw func(s sdktrace.ReadOnlySpan, depth int)
	draw = func(s sdktrace.ReadOnlySpan, depth int) {
		const scale = 4 * time.Millisecond
		id, start, length := s.SpanContext().SpanID(), s.StartTime().Sub(root.StartTime()), s.EndTime().Sub(s.StartTime())
		sum += length
		mark, waited := " ", ""
		if critical[id] {
			mark, waited = "*", ms(self[id])
		}
		fmt.Fprintf(w, "%s %-32s %8s %8s %12s  %s%s\n", mark, strings.Repeat("  ", depth)+s.Name(), ms(start), ms(length), waited,
			strings.Repeat(" ", int(start/scale)), strings.Repeat("█", max(1, int(length/scale))))
		kids := children[id]
		slices.SortFunc(kids, func(a, b sdktrace.ReadOnlySpan) int {
			return cmp.Compare(a.StartTime().UnixNano(), b.StartTime().UnixNano())
		})
		for _, k := range kids {
			draw(k, depth+1)
		}
	}
	draw(root, 0)
	fmt.Fprintf(w, "\nThe customer waited %s. All spans together last %s\n", ms(root.EndTime().Sub(root.StartTime())), ms(sum))
}

func ms(d time.Duration) string { return fmt.Sprintf("%.1f ms", float64(d)/1e6) }
