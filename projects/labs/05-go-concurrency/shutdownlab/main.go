// Command shutdownlab shuts the same small service down four ways under load
// and counts what each sequence loses.
//
// The service: an HTTP server with a 200 ms /work handler (writes to a store,
// then enqueues a follow-up job), a long-lived /stream handler, a background
// worker that persists queued jobs to the store, and the store itself.
//
//	go run ./05-go-concurrency/shutdownlab
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var errClosed = errors.New("store closed")

// ---- the service's parts ----------------------------------------------------

type store struct {
	mu     sync.Mutex
	closed bool
	n      int
}

func (s *store) Put() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errClosed
	}
	s.n++
	return nil
}

func (s *store) Close() { s.mu.Lock(); s.closed = true; s.mu.Unlock() }

type worker struct {
	jobs                  chan int
	done                  chan struct{}
	enqueued, saved, lost atomic.Int64
}

func newWorker(st *store) *worker {
	w := &worker{jobs: make(chan int, 10_000), done: make(chan struct{})}
	go func() {
		defer close(w.done)
		for range w.jobs { // drains the queue before exiting
			time.Sleep(25 * time.Millisecond) // 40 jobs/s against ~80/s arriving: a backlog builds
			if st.Put() != nil {
				w.lost.Add(1)
			} else {
				w.saved.Add(1)
			}
		}
	}()
	return w
}

// Close stops accepting jobs and waits for the queue to drain. Producers must
// already be stopped: a send on a closed channel panics.
func (w *worker) Close() { close(w.jobs); <-w.done }

type service struct {
	phases    []string
	srv       *http.Server
	ln        net.Listener
	st        *store
	w         *worker
	longLived chan struct{} // closed to tell long-lived handlers to finish
	cancelAll context.CancelFunc
}

func newService() *service {
	s := &service{st: &store{}, longLived: make(chan struct{})}
	s.w = newWorker(s.st)
	base, cancel := context.WithCancel(context.Background())
	s.cancelAll = cancel

	mux := http.NewServeMux()
	mux.HandleFunc("/work", func(w http.ResponseWriter, r *http.Request) {
		select { // 200 ms of work that honours cancellation (Chapter 2)
		case <-time.After(200 * time.Millisecond):
		case <-r.Context().Done():
			http.Error(w, "cancelled", http.StatusServiceUnavailable)
			return
		}
		if err := s.st.Put(); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		s.w.jobs <- 1
		s.w.enqueued.Add(1)
	})
	mux.HandleFunc("/stream", func(w http.ResponseWriter, r *http.Request) {
		f := w.(http.Flusher)
		t := time.NewTicker(50 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-s.longLived:
				fmt.Fprintln(w, "bye")
				return
			case <-t.C:
				fmt.Fprintln(w, "tick")
				f.Flush()
			}
		}
	})
	s.srv = &http.Server{
		Handler:     mux,
		BaseContext: func(net.Listener) context.Context { return base },
	}
	s.ln, _ = net.Listen("tcp", "127.0.0.1:0")
	go s.srv.Serve(s.ln)
	return s
}

// phase runs f and records how long it took.
func (s *service) phase(name string, f func()) {
	t := time.Now()
	f()
	s.phases = append(s.phases, fmt.Sprintf("%s %v", name, time.Since(t).Round(time.Millisecond)))
}

// ---- the four shutdown sequences --------------------------------------------

type step struct {
	name string
	run  func(s *service) (shutdownErr error)
}

const budget = 3 * time.Second

var sequences = []step{
	{"A: store first, then server, then worker", func(s *service) error {
		s.phase("store", s.st.Close)
		ctx, cancel := context.WithTimeout(context.Background(), budget)
		defer cancel()
		var err error
		s.phase("server", func() { err = s.srv.Shutdown(ctx); s.srv.Close() })
		s.phase("worker", s.w.Close)
		return err
	}},
	{"B: server, worker, store (Shutdown only)", func(s *service) error {
		ctx, cancel := context.WithTimeout(context.Background(), budget)
		defer cancel()
		var err error
		s.phase("server", func() { err = s.srv.Shutdown(ctx); s.srv.Close() }) // waits for /stream
		s.phase("worker", s.w.Close)
		s.phase("store", s.st.Close)
		return err
	}},
	{"C: as B, cancelling every request context", func(s *service) error {
		s.srv.RegisterOnShutdown(s.cancelAll)
		ctx, cancel := context.WithTimeout(context.Background(), budget)
		defer cancel()
		var err error
		s.phase("server", func() { err = s.srv.Shutdown(ctx); s.srv.Close() })
		s.phase("worker", s.w.Close)
		s.phase("store", s.st.Close)
		return err
	}},
	{"D: as B, notifying only long-lived handlers", func(s *service) error {
		s.srv.RegisterOnShutdown(func() { close(s.longLived) })
		ctx, cancel := context.WithTimeout(context.Background(), budget)
		defer cancel()
		var err error
		s.phase("server", func() { err = s.srv.Shutdown(ctx); s.srv.Close() })
		s.phase("worker", s.w.Close)
		s.phase("store", s.st.Close)
		return err
	}},
}

// ---- load and measurement -----------------------------------------------------

type tally struct {
	inflightAtSignal, inflightOK             atomic.Int64
	ok, status5xx, transport, afterSignalReq atomic.Int64
}

func main() {
	fmt.Printf("16 clients POSTing /work (200 ms), 2 clients holding /stream open,\n")
	fmt.Printf("shutdown signal at t=1s, shutdown budget %v\n\n", budget)
	for _, seq := range sequences {
		run(seq)
	}
}

func run(seq step) {
	s := newService()
	url := "http://" + s.ln.Addr().String()
	var t tally
	var signal atomic.Int64 // unix nanos of the signal; 0 before
	stopClients := make(chan struct{})
	var clients sync.WaitGroup

	client := &http.Client{Timeout: 10 * time.Second}
	for range 16 {
		clients.Go(func() {
			for {
				select {
				case <-stopClients:
					return
				default:
				}
				start := time.Now().UnixNano()
				resp, err := client.Post(url+"/work", "text/plain", nil)
				sig := signal.Load()
				inflight := sig != 0 && start < sig
				if inflight {
					t.inflightAtSignal.Add(1)
				} else if sig != 0 {
					t.afterSignalReq.Add(1)
				}
				switch {
				case err != nil:
					t.transport.Add(1)
					time.Sleep(10 * time.Millisecond)
				case resp.StatusCode >= 500:
					t.status5xx.Add(1)
					resp.Body.Close()
				default:
					t.ok.Add(1)
					if inflight {
						t.inflightOK.Add(1)
					}
					resp.Body.Close()
				}
			}
		})
	}
	streamEnds := make(chan time.Duration, 2)
	for range 2 {
		go func() {
			resp, err := http.Get(url + "/stream")
			if err != nil {
				streamEnds <- -1
				return
			}
			sc := bufio.NewScanner(resp.Body)
			for sc.Scan() {
			}
			resp.Body.Close()
			streamEnds <- time.Duration(time.Now().UnixNano() - signal.Load())
		}()
	}

	time.Sleep(time.Second)
	signal.Store(time.Now().UnixNano())
	t0 := time.Now()
	err := seq.run(s)
	total := time.Since(t0)
	close(stopClients)
	clients.Wait()
	e1, e2 := <-streamEnds, <-streamEnds

	errStr := "nil"
	if err != nil {
		errStr = err.Error()
	}
	fmt.Println(seq.name)
	fmt.Printf("  shutdown took %v (%s); Shutdown returned %s\n",
		total.Round(time.Millisecond), strings.Join(s.phases, ", "), errStr)
	fmt.Printf("  in flight at signal: %d, completed OK: %d\n", t.inflightAtSignal.Load(), t.inflightOK.Load())
	fmt.Printf("  responses: %d OK, %d 5xx; %d refused/reset after the listener closed\n",
		t.ok.Load(), t.status5xx.Load(), t.transport.Load())
	fmt.Printf("  follow-up jobs: %d enqueued, %d saved, %d lost\n",
		s.w.enqueued.Load(), s.w.saved.Load(), s.w.lost.Load())
	fmt.Printf("  streams ended %v and %v after the signal\n\n",
		e1.Round(time.Millisecond), e2.Round(time.Millisecond))
}
