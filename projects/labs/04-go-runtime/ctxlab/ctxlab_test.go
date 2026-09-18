// Package ctxlab measures context: what deriving one costs, what a Value
// lookup costs as the chain grows, how fast cancellation propagates through
// a tree of goroutines, and the goroutine a custom Context implementation
// silently spawns.
//
//	go test ./04-go-runtime/ctxlab -run '^$' -bench . -benchmem -count 6
//	go test ./04-go-runtime/ctxlab -run Propagate -v
package ctxlab

import (
	"context"
	"fmt"
	"runtime"
	"sync"
	"testing"
	"time"
)

var (
	sink    any
	sinkCtx context.Context
)

// --- deriving a context ---

func BenchmarkWithCancel(b *testing.B) {
	b.ReportAllocs()
	root := context.Background()
	for b.Loop() {
		ctx, cancel := context.WithCancel(root)
		sinkCtx = ctx
		cancel()
	}
}

// The same, but touching Done() -- which is where the channel is actually
// allocated, because cancelCtx creates it lazily.
func BenchmarkWithCancelDone(b *testing.B) {
	b.ReportAllocs()
	root := context.Background()
	for b.Loop() {
		ctx, cancel := context.WithCancel(root)
		sink = ctx.Done()
		cancel()
	}
}

func BenchmarkWithTimeout(b *testing.B) {
	b.ReportAllocs()
	root := context.Background()
	for b.Loop() {
		ctx, cancel := context.WithTimeout(root, time.Hour)
		sinkCtx = ctx
		cancel()
	}
}

func BenchmarkWithValue(b *testing.B) {
	b.ReportAllocs()
	root := context.Background()
	for b.Loop() {
		sinkCtx = context.WithValue(root, ctxKey(0), 1)
	}
}

// --- Value lookup is a linear walk up the chain ---

type ctxKey int

func chain(depth int) context.Context {
	ctx := context.Background()
	for i := range depth {
		ctx = context.WithValue(ctx, ctxKey(i), i)
	}
	return ctx
}

func benchLookup(b *testing.B, depth int) {
	ctx := chain(depth)
	want := ctxKey(0) // the OLDEST key: the full walk
	b.ResetTimer()
	for b.Loop() {
		sink = ctx.Value(want)
	}
}

func BenchmarkValueDepth1(b *testing.B)  { benchLookup(b, 1) }
func BenchmarkValueDepth5(b *testing.B)  { benchLookup(b, 5) }
func BenchmarkValueDepth20(b *testing.B) { benchLookup(b, 20) }
func BenchmarkValueDepth50(b *testing.B) { benchLookup(b, 50) }

// A miss walks the whole chain and then some.
func BenchmarkValueMissDepth20(b *testing.B) {
	ctx := chain(20)
	b.ResetTimer()
	for b.Loop() {
		sink = ctx.Value(ctxKey(-1))
	}
}

// --- checking Done() in a hot loop ---

func BenchmarkDoneSelect(b *testing.B) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := ctx.Done()
	for b.Loop() {
		select {
		case <-done:
		default:
		}
	}
}

func BenchmarkDoneSelectNoCache(b *testing.B) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for b.Loop() {
		select {
		case <-ctx.Done():
		default:
		}
	}
}

func BenchmarkErrCheck(b *testing.B) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for b.Loop() {
		sink = ctx.Err()
	}
}

// --- how fast does cancellation reach N waiters? ---

// Measures the wall time from cancel() until every derived context has
// observed it. Per-goroutine latencies are not measured: on this platform
// they are below the clock's resolution for small N, and the aggregate is
// the number that matters anyway.
func TestPropagate(t *testing.T) {
	for _, n := range []int{100, 1_000, 10_000, 100_000} {
		root, cancel := context.WithCancel(context.Background())
		var wg sync.WaitGroup

		for range n {
			ctx, c := context.WithCancel(root)
			defer c()
			wg.Go(func() { <-ctx.Done() })
		}
		// let every goroutine reach the receive
		time.Sleep(300 * time.Millisecond)

		start := time.Now()
		cancel()
		cancelReturned := time.Since(start)
		wg.Wait()
		all := time.Since(start)

		fmt.Printf("  %7d derived contexts: cancel() returned in %10v, all observed in %10v (%v each)\n",
			n, cancelReturned.Round(time.Microsecond), all.Round(time.Microsecond),
			(all / time.Duration(n)).Round(time.Nanosecond))
	}
}

// --- the trap, and how narrow it actually is ---
//
// propagateCancel finds the nearest *cancelCtx by asking the parent for an
// internal key via Value(). So the question is not "is the parent a custom
// type?" but "does the parent's Value() reach the *cancelCtx?".

// embedCtx is the common way application code wraps a context: embed the
// interface. Value() is promoted, so the lookup still reaches the parent.
type embedCtx struct {
	context.Context
	RequestID string
}

// opaqueCtx implements Context itself and answers Value() only for its own
// key. The internal lookup fails, so context has no choice but to spawn a
// goroutine per derived context to watch the parent.
type opaqueCtx struct {
	parent    context.Context
	RequestID string
}

func (c opaqueCtx) Deadline() (time.Time, bool) { return c.parent.Deadline() }
func (c opaqueCtx) Done() <-chan struct{}       { return c.parent.Done() }
func (c opaqueCtx) Err() error                  { return c.parent.Err() }
func (c opaqueCtx) Value(key any) any {
	if key == ctxKey(-99) {
		return c.RequestID
	}
	return nil // <-- the bug: does not delegate
}

func TestCustomContextSpawnsGoroutines(t *testing.T) {
	const n = 1000

	parent, cancelParent := context.WithCancel(context.Background())
	defer cancelParent()

	derive := func(from context.Context) int {
		runtime.GC()
		before := runtime.NumGoroutine()
		cancels := make([]context.CancelFunc, 0, n)
		for range n {
			_, c := context.WithCancel(from)
			cancels = append(cancels, c)
		}
		time.Sleep(100 * time.Millisecond)
		delta := runtime.NumGoroutine() - before
		for _, c := range cancels {
			c()
		}
		return delta
	}

	t.Logf("parent *cancelCtx directly:        +%d goroutines for %d derived contexts",
		derive(parent), n)
	t.Logf("parent wrapped by embedding:       +%d goroutines for %d derived contexts",
		derive(embedCtx{Context: parent, RequestID: "abc"}), n)
	t.Logf("parent wrapped, Value not delegated: +%d goroutines for %d derived contexts",
		derive(opaqueCtx{parent: parent, RequestID: "abc"}), n)
}
