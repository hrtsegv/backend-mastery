// Package chanlab measures what channels cost: unbuffered vs. buffered,
// the hand-off between goroutines, select, and channels compared with the
// cheaper primitives they are often used instead of.
//
//	go test ./04-go-runtime/chanlab -run '^$' -bench . -count 6
package chanlab

import (
	"sync"
	"sync/atomic"
	"testing"
)

// Send and receive on the same goroutine: no hand-off, just the channel's own
// bookkeeping (the buffered fast path in runtime/chan.go).
func BenchmarkBufferedSameGoroutine(b *testing.B) {
	ch := make(chan int, 1)
	for b.Loop() {
		ch <- 1
		<-ch
	}
}

// A large buffer so sends rarely block: still the fast path, but exercising
// the ring buffer rather than the direct hand-off.
func BenchmarkBufferedBatch(b *testing.B) {
	const n = 1024
	ch := make(chan int, n)
	for b.Loop() {
		for i := range n {
			ch <- i
		}
		for range n {
			<-ch
		}
	}
	b.ReportMetric(float64(n), "sends/op")
}

// Unbuffered ping-pong between two goroutines: every operation is a
// scheduler hand-off (two goroutine switches per round trip).
func BenchmarkUnbufferedPingPong(b *testing.B) {
	ping, pong := make(chan struct{}), make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range b.N {
			<-ping
			pong <- struct{}{}
		}
	}()
	b.ResetTimer()
	for range b.N {
		ping <- struct{}{}
		<-pong
	}
	b.StopTimer()
	<-done
}

// A producer/consumer pair over a buffered channel: the realistic pipeline
// shape, where the buffer absorbs jitter and hand-offs are amortised.
func BenchmarkProducerConsumer(b *testing.B) {
	ch := make(chan int, 128)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range ch {
		}
	}()
	b.ResetTimer()
	for i := range b.N {
		ch <- i
	}
	close(ch)
	b.StopTimer()
	<-done
}

// select over two ready channels: the cost of the select machinery itself.
func BenchmarkSelectTwoReady(b *testing.B) {
	a := make(chan int, 1)
	c := make(chan int, 1)
	for b.Loop() {
		a <- 1
		select {
		case <-a:
		case <-c:
		}
	}
}

// select with a default: the non-blocking poll idiom.
func BenchmarkSelectDefault(b *testing.B) {
	a := make(chan int)
	for b.Loop() {
		select {
		case <-a:
		default:
		}
	}
}

// The same counter guarded three ways, for the comparison the chapter draws.
func BenchmarkCounterChannel(b *testing.B) {
	sem := make(chan struct{}, 1)
	var v int64
	for b.Loop() {
		sem <- struct{}{}
		v++
		<-sem
	}
	sinkI = v
}

func BenchmarkCounterMutex(b *testing.B) {
	var mu sync.Mutex
	var v int64
	for b.Loop() {
		mu.Lock()
		v++
		mu.Unlock()
	}
	sinkI = v
}

func BenchmarkCounterAtomic(b *testing.B) {
	var v atomic.Int64
	for b.Loop() {
		v.Add(1)
	}
	sinkI = v.Load()
}

var sinkI int64
