// Command sloglab does four things to logs: it lets the program that reads them hang, it
// throws most of them away and counts all the same, it measures their size, and it tries to
// keep a card number out of them.
//
//	go run ./15-observability/sloglab      # 12 s, no server needed
package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

func main() {
	blocked()
	sampled()
	sizes()
	secrets()
}

// 1. The collector of the logs hangs for two seconds. The program writes into a pipe, as it
// does with stdout in a container.
func blocked() {
	fmt.Println("1. 1,000 requests/s write one line each. After 1 s, the reader of the logs hangs for 2 s")
	fmt.Printf("   %-36s %16s %18s %12s\n", "", "slowest request", "more than 100 ms", "lines lost")
	for _, async := range []bool{false, true} {
		r, w, err := os.Pipe()
		if err != nil {
			panic(err)
		}
		began := time.Now()
		go func() { // the reader
			buf := make([]byte, 1<<16)
			for {
				if d := time.Since(began); d > time.Second && d < 3*time.Second {
					time.Sleep(3*time.Second - d)
				}
				if _, err := r.Read(buf); err != nil {
					return
				}
			}
		}()
		var out io.Writer = w
		var buffer *dropWriter
		name := "write directly"
		if async {
			buffer = newDropWriter(w, 1000)
			out, name = buffer, "a buffer of 1,000 lines, then drop"
		}
		logger := slog.New(slog.NewJSONHandler(out, nil)).With("service", "orders", "version", "1.42.0", "region", "eu-west")
		var mu sync.Mutex
		var took []time.Duration
		var wg sync.WaitGroup
		tick := time.NewTicker(time.Millisecond)
		for range 4000 {
			t := <-tick.C
			wg.Go(func() {
				logger.LogAttrs(context.Background(), slog.LevelInfo, "request complete", slog.String("method", "POST"), slog.String("route", "/orders/{id}"),
					slog.Int("status", 200), slog.Int64("ms", 12), slog.String("request_id", "01JQ8Z6E4V9K2M7T3B5N8R1XWD"), slog.String("trace_id", "4bf92f3577b34da6a3ce929d0e0e4736"))
				d := time.Since(t)
				mu.Lock()
				took = append(took, d)
				mu.Unlock()
			})
		}
		wg.Wait()
		tick.Stop()
		slices.Sort(took)
		slow := 0
		for _, d := range took {
			if d > 100*time.Millisecond {
				slow++
			}
		}
		lost := int64(0)
		if buffer != nil {
			lost = buffer.dropped.Load()
		}
		fmt.Printf("   %-36s %13d ms %18d %12d\n", name, took[len(took)-1].Milliseconds(), slow, lost)
		w.Close()
	}
}

// dropWriter never lets the caller wait. What does not fit is thrown away and counted.
type dropWriter struct {
	lines   chan []byte
	dropped atomic.Int64
}

func newDropWriter(w io.Writer, n int) *dropWriter {
	d := &dropWriter{lines: make(chan []byte, n)}
	go func() {
		for b := range d.lines {
			w.Write(b)
		}
	}()
	return d
}

func (d *dropWriter) Write(b []byte) (int, error) {
	select {
	case d.lines <- bytes.Clone(b): // slog reuses its buffer
	default:
		d.dropped.Add(1)
	}
	return len(b), nil
}

// 2. A minute in which a database is down. One message comes 60,000 times, five others rarely.
func sampled() {
	type line struct {
		sec int
		msg string
	}
	var lines []line
	for sec := range 60 {
		for range 1000 {
			lines = append(lines, line{sec, "database: connection refused"})
		}
	}
	rare := []string{"certificate expires in 3 days", "payment has no order", "config reload failed", "disk 91% full", "unknown currency XBT"}
	r := rand.New(rand.NewPCG(3, 19))
	for i, m := range rare {
		for range i + 1 {
			at := r.IntN(len(lines))
			lines = slices.Insert(lines, at, line{lines[at].sec, m})
		}
	}
	fmt.Printf("\n2. %d lines in a minute. One message comes 60,000 times, and five others 1 to 5 times\n", len(lines))
	fmt.Printf("   %-44s %8s %14s %26s\n", "", "written", "rare messages", "estimate for the frequent")
	count := func(name string, keep func(line) int) { // keep returns the weight, or 0
		written, estimate, seen := 0, 0, map[string]bool{}
		for _, l := range lines {
			if w := keep(l); w > 0 {
				written++
				if l.msg == lines[0].msg {
					estimate += w
				} else {
					seen[l.msg] = true
				}
			}
		}
		fmt.Printf("   %-44s %8d %9d of 5 %26d\n", name, written, len(seen), estimate)
	}
	count("everything", func(line) int { return 1 })
	count("each line with 1%", func(line) int {
		if r.Float64() < 0.01 {
			return 100
		}
		return 0
	})
	type key struct {
		sec int
		msg string
	}
	n := map[key]int{}
	count("per message and second: first 5, then 1%", func(l line) int {
		k := key{l.sec, l.msg}
		n[k]++
		if n[k] <= 5 {
			return 1
		}
		if r.Float64() < 0.01 {
			return 100
		}
		return 0
	})
}

// 3. What a line weighs.
func sizes() {
	fmt.Println("\n3. The same 100,000 requests as log lines (bytes per line)")
	fmt.Printf("   %-44s %8s %8s\n", "", "raw", "gzip")
	r := rand.New(rand.NewPCG(4, 19))
	hex := func(n int) string {
		const digits = "0123456789abcdef"
		b := make([]byte, n)
		for i := range b {
			b[i] = digits[r.IntN(16)]
		}
		return string(b)
	}
	const n = 100_000
	write := func(name string, f func(l *slog.Logger, i int), h func(io.Writer) slog.Handler) {
		var raw bytes.Buffer
		l := slog.New(h(&raw))
		for i := range n {
			f(l, i)
		}
		size := raw.Len()
		var z bytes.Buffer
		zw := gzip.NewWriter(&z)
		zw.Write(raw.Bytes())
		zw.Close()
		fmt.Printf("   %-44s %8.0f %8.0f\n", name, float64(size)/n, float64(z.Len())/n)
	}
	text := func(w io.Writer) slog.Handler { return slog.NewTextHandler(w, nil) }
	jsonH := func(w io.Writer) slog.Handler { return slog.NewJSONHandler(w, nil) }
	small := func(l *slog.Logger, _ int) {
		l.Info("request complete", "route", "/orders/{id}", "status", 200, "ms", 5+r.IntN(80))
	}
	ids := func(l *slog.Logger, _ int) {
		l.Info("request complete", "route", "/orders/{id}", "status", 200, "ms", 5+r.IntN(80), "trace_id", hex(32), "span_id", hex(16))
	}
	wide := func(l *slog.Logger, _ int) {
		l.Info("request complete", "service", "orders", "version", "1.42.0", "instance", "orders-7d9f-x2x4q", "region", "eu-west", "method", "POST", "route", "/orders/{id}",
			"status", 200, "outcome", "ok", "ms", 5+r.IntN(80), "trace_id", hex(32), "span_id", hex(16), "customer_id", fmt.Sprintf("c-%06d", r.IntN(1e6)), "plan", "pro", "client", "android-8.2",
			"items", 1+r.IntN(9), "cache", "hit", "db_ms", r.IntN(30), "db_queries", 3+r.IntN(3), "bytes_out", 800+r.IntN(4000), "flag_new_checkout", r.IntN(2) == 0)
	}
	write("text, 4 fields", small, text)
	write("JSON, 4 fields", small, jsonH)
	write("JSON, 4 fields and the IDs", ids, jsonH)
	write("JSON, one wide event with 20 fields", wide, jsonH)
}

// 4. Who prints the card number?

type card string

func (card) LogValue() slog.Value { return slog.StringValue("[card]") }

type safeCard string

func (safeCard) LogValue() slog.Value         { return slog.StringValue("[card]") }
func (safeCard) MarshalJSON() ([]byte, error) { return json.Marshal("[card]") }
func (safeCard) Format(s fmt.State, _ rune)   { io.WriteString(s, "[card]") }

func secrets() {
	const number = "4111111111111111"
	fmt.Println("\n4. A type that hides itself from slog, and one that hides itself everywhere")
	fmt.Printf("   %-44s %14s %14s\n", "", "LogValue only", "all three")
	try := func(name string, a, b func(*slog.Logger)) {
		show := func(f func(*slog.Logger)) string {
			var out bytes.Buffer
			f(slog.New(slog.NewJSONHandler(&out, nil)))
			if strings.Contains(out.String(), number) || strings.Contains(out.String(), "tok_live_77") {
				return "VISIBLE"
			}
			return "hidden"
		}
		fmt.Printf("   %-44s %14s %14s\n", name, show(a), show(b))
	}
	type order struct {
		ID   int
		Card card
	}
	type safeOrder struct {
		ID   int
		Card safeCard
	}
	c, s := card(number), safeCard(number)
	try(`"card", c`, func(l *slog.Logger) { l.Info("x", "card", c) }, func(l *slog.Logger) { l.Info("x", "card", s) })
	try(`"order", order{…, c}`, func(l *slog.Logger) { l.Info("x", "order", order{1, c}) }, func(l *slog.Logger) { l.Info("x", "order", safeOrder{1, s}) })
	try(`fmt.Sprintf("%+v", order)`, func(l *slog.Logger) { l.Info(fmt.Sprintf("%+v", order{1, c})) }, func(l *slog.Logger) { l.Info(fmt.Sprintf("%+v", safeOrder{1, s})) })
	try(`"err", fmt.Errorf("card %v declined", c)`, func(l *slog.Logger) { l.Info("x", "err", fmt.Errorf("card %v declined", c)) }, func(l *slog.Logger) { l.Info("x", "err", fmt.Errorf("card %v declined", s)) })
	leak := &url.Error{Op: "Get", URL: "https://bank.example/charge?token=tok_live_77", Err: errors.New("connection refused")}
	try(`"err", err   from http.Get(url with a token)`, func(l *slog.Logger) { l.Info("x", "err", leak) }, func(l *slog.Logger) { l.Info("x", "err", leak) })
}
