// Command oncelab asks what a gateway knows when a connection breaks. First with real HTTP: a
// service closes a connection that nobody has used for a while, just as the gateway sends the next
// request into it. Then counted: which rule for repeating leaves how many customers with an error,
// and how many orders are carried out twice?
//
//	go run ./22-advanced-projects/oncelab    # 25 s
package main

import (
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	serviceIdle = 200 * time.Millisecond // a service that closes early, 25 times faster than Node.js' 5 s
	customers   = 400
	length      = 4 * time.Second
)

func main() {
	log.SetOutput(io.Discard)
	race()
	rules()
}

// ---- 1. the last moment of a connection

func race() {
	fmt.Printf("1. A service closes a connection after %v without a request. %d connections, a pause of %v on average.\n", serviceIdle, customers, serviceIdle)
	fmt.Printf("   %-30s %-14s %-6s %10s %10s %12s %16s\n", "the gateway closes", "one way takes", "", "requests", "errors", "one of", "of these done")
	for _, c := range []struct {
		name   string
		idle   time.Duration
		way    time.Duration
		method string
	}{
		{"later than the service", time.Minute, 250 * time.Microsecond, "POST"},
		{"later than the service", time.Minute, time.Millisecond, "POST"},
		{"later than the service", time.Minute, 5 * time.Millisecond, "POST"},
		{"later than the service", time.Minute, 5 * time.Millisecond, "GET"},
		{"earlier, after 150 ms", 150 * time.Millisecond, 5 * time.Millisecond, "POST"},
	} {
		sent, failed, done := play(c.idle, c.way, c.method)
		one := "-"
		if failed > 0 {
			one = fmt.Sprint(sent / failed)
		}
		fmt.Printf("   %-30s %-14v %-6s %10d %10d %12s %16d\n", c.name, c.way, c.method, sent, failed, one, done)
	}
}

func play(idle, way time.Duration, method string) (sent, failed, done int64) {
	var carriedOut sync.Map
	service := &http.Server{IdleTimeout: serviceIdle, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		carriedOut.Store(r.Header.Get("X-Id"), true)
		w.Write([]byte("ok"))
	})}
	inner, err := net.Listen("tcp", "127.0.0.1:0")
	check(err)
	go service.Serve(inner)
	defer service.Close()
	outer, err := net.Listen("tcp", "127.0.0.1:0")
	check(err)
	defer outer.Close()
	go wire(outer, inner.Addr().String(), way)

	var a, f, d atomic.Int64
	var wg sync.WaitGroup
	for i := range customers {
		wg.Go(func() {
			r := rand.New(rand.NewPCG(22, uint64(i)))
			t := &http.Transport{IdleConnTimeout: idle}
			defer t.CloseIdleConnections()
			for n, start := 0, time.Now(); time.Since(start) < length; n++ {
				time.Sleep(time.Duration(r.ExpFloat64() * float64(serviceIdle)))
				var body io.Reader
				if method == "POST" {
					body = strings.NewReader("an order")
				}
				q, err := http.NewRequest(method, "http://"+outer.Addr().String()+"/", body)
				check(err)
				id := fmt.Sprintf("%d-%d", i, n)
				q.Header.Set("X-Id", id)
				a.Add(1)
				resp, err := t.RoundTrip(q)
				if err != nil {
					f.Add(1)
					time.Sleep(2 * way)
					if _, ok := carriedOut.Load(id); ok {
						d.Add(1)
					}
					continue
				}
				io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
			}
		})
	}
	wg.Wait()
	return a.Load(), f.Load(), d.Load()
}

// wire is a network on which everything takes a while, the end of a connection too.
func wire(l net.Listener, to string, way time.Duration) {
	for {
		a, err := l.Accept()
		if err != nil {
			return
		}
		go func() {
			b, err := net.Dial("tcp", to)
			if err != nil {
				a.Close()
				return
			}
			carry := func(from, to net.Conn) {
				buf := make([]byte, 4096)
				for {
					n, err := from.Read(buf)
					time.Sleep(way)
					if n > 0 {
						to.Write(buf[:n])
					}
					if err != nil {
						to.Close()
						return
					}
				}
			}
			go carry(a, b)
			carry(b, a)
		}()
	}
}

func check(err error) {
	if err != nil {
		panic(err)
	}
}

// ---- 2. rules for repeating

func rules() {
	const n = 1_000_000
	fmt.Printf("\n2. A million requests, 80%% of them only read. 1%% of the attempts find nobody, 0.5%% die before the work, 0.5%% after it.\n")
	fmt.Printf("   %-46s %10s %16s %14s\n", "the gateway repeats", "errors", "of these done", "done twice")
	type rule struct {
		name  string
		again func(reads, sent bool) bool
		key   bool
	}
	for _, x := range []rule{
		{"never", func(_, _ bool) bool { return false }, false},
		{"if nothing was sent", func(_, sent bool) bool { return !sent }, false},
		{"... and what only reads", func(reads, sent bool) bool { return !sent || reads }, false},
		{"everything", func(_, _ bool) bool { return true }, false},
		{"everything, and the service knows the key", func(_, _ bool) bool { return true }, true},
	} {
		r := rand.New(rand.NewPCG(22, 8))
		errors, though, twice := 0, 0, 0
		for range n {
			reads := r.Float64() < 0.8
			done, ok := 0, false
			for attempt := 0; attempt < 2 && !ok; attempt++ {
				p, sent := r.Float64(), true
				switch {
				case p < 0.010:
					sent = false
				case p < 0.015:
				case p < 0.020:
					done++
				default:
					done++
					ok = true
				}
				if !ok && !x.again(reads, sent) {
					break
				}
			}
			if x.key {
				done = min(done, 1)
			}
			if !ok {
				errors++
				if done > 0 && !reads {
					though++
				}
			}
			if done > 1 && !reads {
				twice++
			}
		}
		fmt.Printf("   %-46s %10d %16d %14d\n", x.name, errors, though, twice)
	}
	fmt.Println("   (done: an order or a payment was carried out. Reading twice does no harm and isn't counted)")
}
