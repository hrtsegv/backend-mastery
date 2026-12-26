package main

// SPOILER: this file gives the four incidents away. Search for them first, with the
// dashboard, the traces and the logs.

import (
	"context"
	"fmt"
	"math/rand/v2"
	"net/http"
	"strconv"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

type incident struct {
	number int
	active func() bool
}

func (in incident) is(n int) bool { return in.number == n && in.active() }

// 1: One of the two instances of orders waits for a lock in 30% of its requests. There is no
// span for it, so the trace has a gap.
func (in incident) orders(instance int) {
	if in.is(1) && instance == 1 && rand.Float64() < 0.3 {
		time.Sleep(700 * time.Millisecond)
	}
}

// 2: A new version calls stock once per item, one after the other, instead of once per order.
func (in incident) reserve(ctx context.Context, s *service, r *http.Request, url string) error {
	items, _ := strconv.Atoi(r.Header.Get("X-Items"))
	trace.SpanFromContext(ctx).SetAttributes(attribute.Int("order.items", items))
	calls := 1
	if in.is(2) {
		calls = items
	}
	for range calls {
		if err := s.call(ctx, "stock", url, r.Header); err != nil {
			return err
		}
	}
	return nil
}

// 3: Payments does not answer 8% of the requests. The caller tries again after 800 ms, and
// the second attempt works. So there is no failed order.
func (in incident) payments(ctx context.Context, r *http.Request) {
	if in.is(3) && r.Header.Get("X-Attempt") != "2" && rand.Float64() < 0.08 {
		<-ctx.Done()
	}
}

func (in incident) charge(ctx context.Context, s *service, r *http.Request, url string) error {
	var err error
	for attempt := 1; attempt <= 2; attempt++ {
		h := r.Header.Clone()
		h.Set("X-Attempt", strconv.Itoa(attempt))
		c, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
		err = s.call(c, "payments", url, h)
		cancel()
		if err == nil {
			return nil
		}
	}
	return fmt.Errorf("charge: %w", err)
}

// 4: The mail server takes 60 ms per mail. The mailer sends one at a time, and 40 per second
// arrive. All HTTP requests are as fast as before.
func (in incident) mail(ctx context.Context, s *service) {
	if in.is(4) {
		s.work(ctx, "smtp greeting", 60*time.Millisecond)
	}
}
