// Command cancellab blocks a goroutine in each common blocking operation,
// cancels its context, and measures how long the goroutine takes to notice --
// or reports that it never does. The point: context cancellation reaches only
// the operations that were written to listen for it.
//
//	go run ./05-go-concurrency/cancellab
package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"sort"
	"sync"
	"time"

	"golang.org/x/sync/semaphore"
)

const giveUp = 2 * time.Second

type result struct {
	name    string
	latency time.Duration // median over trials; -1 = never returned
	note    string
}

// op blocks until it returns. It receives the context it should honour and
// a cleanup that unblocks it for real after the measurement (so the lab
// itself does not leak).
type op struct {
	name  string
	note  string
	setup func() (run func(ctx context.Context), release func())
}

func main() {
	ops := []op{
		{"select on chan + ctx.Done()", "cancellable by construction", func() (func(context.Context), func()) {
			ch := make(chan int)
			return func(ctx context.Context) {
				select {
				case <-ch:
				case <-ctx.Done():
				}
			}, func() {}
		}},
		{"plain channel receive", "ctx is not consulted", func() (func(context.Context), func()) {
			ch := make(chan int)
			return func(ctx context.Context) { <-ch }, func() { close(ch) }
		}},
		{"sync.Mutex.Lock", "no ctx-aware Lock exists", func() (func(context.Context), func()) {
			var mu sync.Mutex
			mu.Lock()
			return func(ctx context.Context) { mu.Lock(); mu.Unlock() }, func() { mu.Unlock() }
		}},
		{"semaphore.Weighted.Acquire(ctx)", "x/sync: the ctx-aware lock", func() (func(context.Context), func()) {
			s := semaphore.NewWeighted(1)
			s.Acquire(context.Background(), 1)
			return func(ctx context.Context) {
				if s.Acquire(ctx, 1) == nil {
					s.Release(1)
				}
			}, func() { s.Release(1) }
		}},
		{"sync.WaitGroup.Wait", "no ctx-aware Wait exists", func() (func(context.Context), func()) {
			var wg sync.WaitGroup
			wg.Add(1)
			return func(ctx context.Context) { wg.Wait() }, func() { wg.Done() }
		}},
		{"time.Sleep(1h)", "not cancellable", func() (func(context.Context), func()) {
			return func(ctx context.Context) { time.Sleep(time.Hour) }, nil
		}},
		{"timer + select on ctx.Done()", "the cancellable sleep", func() (func(context.Context), func()) {
			return func(ctx context.Context) {
				t := time.NewTimer(time.Hour)
				defer t.Stop()
				select {
				case <-t.C:
				case <-ctx.Done():
				}
			}, func() {}
		}},
		{"net.Conn.Read", "ctx is not consulted", func() (func(context.Context), func()) {
			c1, c2 := tcpPair()
			return func(ctx context.Context) { c1.Read(make([]byte, 1)) }, func() { c1.Close(); c2.Close() }
		}},
		{"net.Conn.Read + AfterFunc deadline", "context.AfterFunc sets a past deadline", func() (func(context.Context), func()) {
			c1, c2 := tcpPair()
			return func(ctx context.Context) {
				stop := context.AfterFunc(ctx, func() { c1.SetReadDeadline(time.Unix(1, 0)) })
				defer stop()
				c1.Read(make([]byte, 1))
			}, func() { c1.Close(); c2.Close() }
		}},
		{"http.Client.Do(req with ctx)", "net/http wires ctx to the connection", func() (func(context.Context), func()) {
			block := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				select {
				case <-block:
				case <-r.Context().Done():
				}
			}))
			return func(ctx context.Context) {
					req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL, nil)
					if resp, err := http.DefaultClient.Do(req); err == nil {
						io.Copy(io.Discard, resp.Body)
						resp.Body.Close()
					}
				}, func() {
					close(block)
					srv.Close()
				}
		}},
		{"os.Pipe read", "a file read: ctx is not consulted", func() (func(context.Context), func()) {
			r, w, _ := os.Pipe()
			return func(ctx context.Context) { r.Read(make([]byte, 1)) }, func() { w.Close(); r.Close() }
		}},
		{"os.Pipe read + AfterFunc deadline", "works only where pipes are pollable", func() (func(context.Context), func()) {
			r, w, _ := os.Pipe()
			return func(ctx context.Context) {
				stop := context.AfterFunc(ctx, func() { r.SetReadDeadline(time.Unix(1, 0)) })
				defer stop()
				r.Read(make([]byte, 1))
			}, func() { w.Close(); r.Close() }
		}},
		{"CPU loop, ctx.Err() every 1e6 iters", "cooperative: latency = check interval", func() (func(context.Context), func()) {
			return func(ctx context.Context) {
				x := 0
				for i := 0; ; i++ {
					x += i
					if i%1_000_000 == 0 && ctx.Err() != nil {
						sink = x
						return
					}
				}
			}, func() {}
		}},
	}

	fmt.Printf("%s/%s, median of 5 trials, give up after %v\n\n", runtime.GOOS, runtime.GOARCH, giveUp)
	fmt.Printf("%-38s %-16s %s\n", "blocking operation", "cancel -> return", "")
	fmt.Printf("%-38s %-16s %s\n", "------------------", "----------------", "")
	for _, o := range ops {
		r := measure(o)
		lat := "NEVER"
		switch {
		case r.latency == 0:
			lat = "< clock step" // below time.Now()'s resolution (~0.5 ms on Windows)
		case r.latency > 0:
			lat = r.latency.Round(time.Microsecond).String()
		}
		fmt.Printf("%-38s %-16s %s\n", r.name, lat, r.note)
	}
}

func measure(o op) result {
	const trials = 5
	var lats []time.Duration
	for range trials {
		run, release := o.setup()
		ctx, cancel := context.WithCancel(context.Background())
		returned := make(chan time.Time, 1)
		go func() {
			run(ctx)
			returned <- time.Now()
		}()
		time.Sleep(50 * time.Millisecond) // let it block
		start := time.Now()
		cancel()
		select {
		case at := <-returned:
			lats = append(lats, at.Sub(start))
		case <-time.After(giveUp):
			if release != nil {
				release() // unblock it for real so the lab does not leak
			}
			return result{o.name, -1, o.note}
		}
		if release != nil {
			release()
		}
	}
	sort.Slice(lats, func(i, j int) bool { return lats[i] < lats[j] })
	return result{o.name, lats[len(lats)/2], o.note}
}

func tcpPair() (net.Conn, net.Conn) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	defer ln.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		c, _ := ln.Accept()
		accepted <- c
	}()
	c1, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		panic(err)
	}
	return c1, <-accepted
}

var sink int
