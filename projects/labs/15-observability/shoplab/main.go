// Command shoplab is a small shop that you can watch: a gateway, two instances of orders,
// stock, payments, and a mailer behind a queue. They run in one process, but each has its own
// port, metrics and traces, and they speak HTTP with each other. After 30 seconds, one of
// four incidents begins. Find out what it is, without reading incidents.go.
//
//	go run ./15-observability/shoplab                  # healthy
//	go run ./15-observability/shoplab -incident 1      # ... 2, 3, 4. Needs compose.yaml
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync/atomic"
	"time"

	"backend-mastery/labs/15-observability/internal/lab"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

type message struct {
	at      time.Time
	order   string
	headers propagation.MapCarrier
}

func main() {
	number := flag.Int("incident", 0, "1 to 4, or 0 for none")
	length := flag.Duration("for", 3*time.Minute, "how long to run")
	after := flag.Duration("after", 30*time.Second, "when the incident begins")
	flag.Parse()
	lab.NeedServers()
	dir, err := os.MkdirTemp("", "shoplab")
	if err != nil {
		log.Fatal(err)
	}
	file, err := os.Create(filepath.Join(dir, "shop.log"))
	if err != nil {
		log.Fatal(err)
	}
	defer file.Close()
	logger := slog.New(slog.NewJSONHandler(file, nil))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, *length)
	defer cancel()
	began := time.Now()
	in := incident{number: *number, active: func() bool { return time.Since(began) > *after }}

	queue := make(chan message, 100_000)
	stock := newService(ctx, "stock", 52204, logger)
	stock.handle("POST /reserve", func(ctx context.Context, r *http.Request) error {
		return stock.work(ctx, "db update stock", 6*time.Millisecond)
	})
	payments := newService(ctx, "payments", 52205, logger)
	payments.handle("POST /charge", func(ctx context.Context, r *http.Request) error {
		in.payments(ctx, r)
		return payments.work(ctx, "bank", 35*time.Millisecond)
	})
	var urls []string
	for i := range 2 {
		orders := newService(ctx, "orders", 52202+i, logger)
		orders.handle("POST /orders", func(ctx context.Context, r *http.Request) error {
			in.orders(i)
			if err := orders.work(ctx, "db insert order", 8*time.Millisecond); err != nil {
				return err
			}
			if err := in.reserve(ctx, orders, r, stock.url+"/reserve"); err != nil {
				return err
			}
			if err := in.charge(ctx, orders, r, payments.url+"/charge"); err != nil {
				return err
			}
			return orders.send(ctx, queue, r.Header.Get("X-Order"))
		})
		urls = append(urls, orders.url)
	}
	gateway := newService(ctx, "gateway", 52201, logger)
	var turn atomic.Int64
	gateway.handle("POST /buy", func(ctx context.Context, r *http.Request) error {
		trace.SpanFromContext(ctx).SetAttributes(attribute.String("client.name", r.Header.Get("X-Client")))
		u := urls[turn.Add(1)%2] + "/orders"
		return gateway.call(ctx, "orders", u, r.Header)
	})
	mailer := newService(ctx, "mailer", 52206, logger)
	go mailer.consume(ctx, queue, in)

	fmt.Printf("The shop is open for %v, with about 40 orders per second.\n\n", *length)
	fmt.Println("   dashboard   http://127.0.0.1:53000/d/shop")
	fmt.Println("   traces      http://127.0.0.1:56686")
	fmt.Println("   queries     http://127.0.0.1:59090")
	fmt.Printf("   logs        %s\n\n", file.Name())
	if *number > 0 {
		fmt.Printf("Incident %d begins in %v.\n", *number, *after)
	}
	shoppers(ctx, gateway.url+"/buy")
	for _, s := range all {
		s.close()
	}
	fmt.Println("The shop is closed. Metrics, traces and logs are still there.")
}

// shoppers buy at random times, whether or not the shop is slow.
func shoppers(ctx context.Context, url string) {
	r := rand.New(rand.NewPCG(1, 22))
	c := &http.Client{Timeout: 10 * time.Second}
	for n := 1; ; n++ {
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Duration(r.ExpFloat64() * float64(25*time.Millisecond))):
		}
		client, items := "web", 1+r.IntN(4)
		switch x := r.Float64(); {
		case x < 0.02:
			client, items = "partner-api", 40+r.IntN(20)
		case x < 0.40:
			client = "android"
		}
		req, _ := http.NewRequest("POST", url, nil)
		req.Header.Set("X-Client", client)
		req.Header.Set("X-Items", fmt.Sprint(items))
		req.Header.Set("X-Order", fmt.Sprintf("o-%06d", n))
		go func() {
			if resp, err := c.Do(req); err == nil {
				io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
			}
		}()
	}
}

// send writes the trace context into the message, as the consumer has no other way to get it.
func (s *service) send(ctx context.Context, q chan message, order string) error {
	ctx, span := s.tracer.Start(ctx, "send mails", trace.WithSpanKind(trace.SpanKindProducer), trace.WithAttributes(
		attribute.String("messaging.system", "lab"), attribute.String("messaging.destination.name", "mails"), attribute.String("messaging.operation.type", "send")))
	defer span.End()
	m := message{at: time.Now(), order: order, headers: propagation.MapCarrier{}}
	propagator.Inject(ctx, m.headers)
	select {
	case q <- m:
		return nil
	default:
		span.SetStatus(codes.Error, "the queue is full")
		return errQueueFull
	}
}

func (s *service) consume(ctx context.Context, q chan message, in incident) {
	for {
		s.waiting.Set(float64(len(q)))
		select {
		case <-ctx.Done():
			return
		case m := <-q:
			s.age.Set(time.Since(m.at).Seconds())
			ctx := propagator.Extract(ctx, m.headers)
			ctx, span := s.tracer.Start(ctx, "process mails", trace.WithSpanKind(trace.SpanKindConsumer), trace.WithAttributes(
				attribute.String("messaging.system", "lab"), attribute.String("messaging.destination.name", "mails"), attribute.String("messaging.operation.type", "process")))
			in.mail(ctx, s)
			s.work(ctx, "smtp", 4*time.Millisecond)
			s.log.LogAttrs(ctx, slog.LevelInfo, "mail sent", slog.String("order", m.order), slog.Float64("age_s", time.Since(m.at).Seconds()), traceID(ctx))
			span.End()
		}
	}
}
