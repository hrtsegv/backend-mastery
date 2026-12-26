// Command costlab calculates what it costs to watch a system. It measures what one span and
// one sample take, with the real formats, and then multiplies: 40 services on 400 instances,
// and 20,000 requests per second, each of which passes through 8 services.
//
//	go run ./15-observability/costlab      # 2 s, no server needed
package main

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"math"
	"math/bits"
	"math/rand/v2"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
)

func main() {
	r := rand.New(rand.NewPCG(1, 21))
	raw, packed := spanSize(r)
	fmt.Println("1. One span with 8 attributes, in the format of OTLP (batches of 512)")
	fmt.Printf("   %.0f bytes, %.0f after gzip\n\n", raw, packed)

	fmt.Println("2. One sample of a time series: 16 bytes (time and value). With Gorilla's compression, which Prometheus uses too:")
	const n = 120 // samples per chunk, as in Prometheus
	bytesPer := func(jitter bool, next func(i int) float64) float64 {
		total := 0
		for range 200 {
			t, w := int64(1_790_000_000_000), &bitWriter{}
			e := encoder{w: w}
			for i := range n {
				at := t + int64(i)*15_000
				if jitter {
					at += r.Int64N(5) - 2
				}
				e.add(at, next(i))
			}
			total += w.n
		}
		return float64(total) / 8 / 200 / n
	}
	var c float64
	counter := func(perStep func() float64) func(int) float64 {
		return func(i int) float64 {
			if i == 0 {
				c = float64(r.IntN(1e6))
			}
			c += perStep()
			return c
		}
	}
	perSample := bytesPer(true, counter(func() float64 { return float64(1500 + r.IntN(50)) }))
	fmt.Printf("   %-52s %5.2f bytes\n", "a counter that stands still", bytesPer(false, counter(func() float64 { return 0 })))
	fmt.Printf("   %-52s %5.2f bytes\n", "the same, scrapes 2 ms early or late", bytesPer(true, counter(func() float64 { return 0 })))
	fmt.Printf("   %-52s %5.2f bytes\n", "a counter with about 100 requests/s", perSample)
	fmt.Printf("   %-52s %5.2f bytes\n", "a gauge with random fractions", bytesPer(true, func(int) float64 { return r.Float64() }))

	const (
		rps, hops, instances = 20_000.0, 8.0, 400.0
		day                  = 86_400.0
		logLine, logGzip     = 478.0, 53.0 // from sloglab: one wide event per request and service
		spansPerHop          = 4.0
		seriesPerInstance    = 1_000.0
		sampleBytes          = 1.5 // the documentation of Prometheus says 1 to 2
	)
	fmt.Println("\n3. A day of everything: 20,000 requests/s, 8 services each, 400 instances")
	fmt.Printf("   %-52s %12s %12s %14s\n", "", "per second", "GB/day raw", "GB/day stored")
	line := func(name string, perSec, rawBytes, stored float64) {
		fmt.Printf("   %-52s %12.0f %12.1f %14.1f\n", name, perSec, perSec*rawBytes*day/1e9, perSec*stored*day/1e9)
	}
	line("logs: one event per request and service", rps*hops, logLine, logGzip)
	line("logs: 6 lines per request and service", rps*hops*6, 206, 37)
	line("traces: 4 spans per service, 100%", rps*hops*spansPerHop, raw, packed)
	line("traces: 1%", rps*hops*spansPerHop/100, raw, packed)
	line("metrics: 1,000 series per instance, every 15 s", instances*seriesPerInstance/15, 16, sampleBytes)
	line("  with a label for 50 customers", instances*seriesPerInstance*50/15, 16, sampleBytes)

	fmt.Println("\n4. What the same day costs if a provider charges 0.50 $ per GB received (raw)")
	price := func(name string, perSec, b float64) {
		gb := perSec * b * day / 1e9
		fmt.Printf("   %-52s %9.0f $ per month\n", name, gb*30*0.5)
	}
	price("logs: 6 lines per request and service", rps*hops*6, 206)
	price("logs: one event per request and service", rps*hops, logLine)
	price("  the same, all errors and 5% of the rest", rps*hops*0.055, logLine)
	price("traces: 100%", rps*hops*spansPerHop, raw)
	price("traces: 1%", rps*hops*spansPerHop/100, raw)
}

func spanSize(r *rand.Rand) (raw, packed float64) {
	id := func(n int) []byte {
		b := make([]byte, n)
		for i := range b {
			b[i] = byte(r.UintN(256))
		}
		return b
	}
	str := func(k, v string) *commonpb.KeyValue {
		return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}}}
	}
	num := func(k string, v int64) *commonpb.KeyValue {
		return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: v}}}
	}
	const n = 512
	batch := &tracepb.ScopeSpans{}
	now := uint64(1_790_000_000_000_000_000)
	for i := range n {
		start := now + uint64(i)*uint64(r.IntN(1e6))
		batch.Spans = append(batch.Spans, &tracepb.Span{
			TraceId: id(16), SpanId: id(8), ParentSpanId: id(8), Name: "POST /orders/{id}", Kind: tracepb.Span_SPAN_KIND_SERVER,
			StartTimeUnixNano: start, EndTimeUnixNano: start + uint64(r.IntN(80e6)),
			Attributes: []*commonpb.KeyValue{str("http.request.method", "POST"), str("http.route", "/orders/{id}"), num("http.response.status_code", 200), str("url.scheme", "http"),
				str("server.address", "orders.internal"), str("client.address", fmt.Sprintf("10.0.%d.%d", r.IntN(256), r.IntN(256))), str("user_agent.original", "okhttp/5.1.0"), str("customer.id", fmt.Sprintf("c-%06d", r.IntN(1e6)))},
		})
	}
	b, err := proto.Marshal(batch)
	if err != nil {
		panic(err)
	}
	var z bytes.Buffer
	zw := gzip.NewWriter(&z)
	zw.Write(b)
	zw.Close()
	return float64(len(b)) / n, float64(z.Len()) / n
}

// encoder follows the paper "Gorilla: A Fast, Scalable, In-Memory Time Series Database" (4.1):
// times as the difference of differences, and values as XOR with the value before. It only
// counts and writes bits. P4.1 will need the way back as well.
type encoder struct {
	w                 *bitWriter
	n                 int
	t, delta          int64
	v                 uint64
	leading, trailing int
}

func (e *encoder) add(t int64, value float64) {
	v := math.Float64bits(value)
	defer func() { e.t, e.v = t, v; e.n++ }()
	if e.n == 0 {
		e.w.write(uint64(t), 64)
		e.w.write(v, 64)
		e.leading = -1
		return
	}
	delta := t - e.t
	switch dod := delta - e.delta; {
	case dod == 0:
		e.w.write(0, 1)
	case dod >= -63 && dod <= 64:
		e.w.write(0b10, 2)
		e.w.write(uint64(dod), 7)
	case dod >= -255 && dod <= 256:
		e.w.write(0b110, 3)
		e.w.write(uint64(dod), 9)
	case dod >= -2047 && dod <= 2048:
		e.w.write(0b1110, 4)
		e.w.write(uint64(dod), 12)
	default:
		e.w.write(0b1111, 4)
		e.w.write(uint64(dod), 32)
	}
	e.delta = delta

	x := v ^ e.v
	if x == 0 {
		e.w.write(0, 1)
		return
	}
	lead, trail := min(bits.LeadingZeros64(x), 31), bits.TrailingZeros64(x)
	if e.leading >= 0 && lead >= e.leading && trail >= e.trailing { // fits into the window of the last one
		e.w.write(0b10, 2)
		e.w.write(x>>e.trailing, 64-e.leading-e.trailing)
		return
	}
	e.leading, e.trailing = lead, trail
	e.w.write(0b11, 2)
	e.w.write(uint64(lead), 5)
	e.w.write(uint64(64-lead-trail), 6)
	e.w.write(x>>trail, 64-lead-trail)
}

type bitWriter struct {
	buf []byte
	n   int
}

func (w *bitWriter) write(v uint64, count int) {
	for i := count - 1; i >= 0; i-- {
		if w.n%8 == 0 {
			w.buf = append(w.buf, 0)
		}
		w.buf[w.n/8] |= byte(v>>i&1) << (7 - w.n%8)
		w.n++
	}
}
