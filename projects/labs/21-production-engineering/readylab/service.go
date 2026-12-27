package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// service is the program under review: flags in memory, saved in a store on the network. Each
// flaw is a thing that its author believes to have solved. Without flaws, it passes the review.
type service struct {
	flaws   map[string]bool
	store   string
	key     string // the secret for the store
	maxBody int64
	client  *http.Client
	log     *slog.Logger
	flags   atomic.Pointer[map[string]feature] // nil until they've been loaded
	saving  atomic.Int32

	mu     sync.Mutex // for changes of flags and for counts
	counts map[[2]string]int
}

type feature struct {
	Key string `json:"key"`
	On  bool   `json:"on"`
}

func serve() {
	s := &service{flaws: map[string]bool{}, counts: map[[2]string]int{},
		store: os.Getenv("STORE"), key: os.Getenv("STORE_KEY"),
		log: slog.New(slog.NewJSONHandler(os.Stdout, nil))}
	for _, f := range strings.Fields(os.Getenv("FLAWS")) {
		s.flaws[f] = true
	}
	var err error
	if s.maxBody, err = strconv.ParseInt(os.Getenv("MAX_BODY"), 10, 64); err != nil {
		if !s.flaws["typo"] {
			s.log.Error("MAX_BODY isn't a number", "value", os.Getenv("MAX_BODY"))
			os.Exit(2)
		}
		s.log.Warn("MAX_BODY isn't a number, using 1 MB")
		s.maxBody = 1 << 20
	}
	pool := &http.Transport{MaxConnsPerHost: 10, MaxIdleConnsPerHost: 10,
		DialContext: (&net.Dialer{Timeout: time.Second}).DialContext}
	s.client = &http.Client{Transport: pool, Timeout: time.Second}
	if s.flaws["conns"] {
		pool.MaxConnsPerHost = 0 // "At most 10" are now kept, but any number may be opened.
	}
	if s.flaws["silent"] {
		s.client.Timeout = 0 // The dialer's timeout only covers the connection, not the answer.
	}
	go s.load()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /flags/{key}", s.counted(s.get))
	mux.HandleFunc("PUT /flags/{key}", s.counted(s.put))
	mux.HandleFunc("GET /healthz", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("GET /readyz", s.ready)
	mux.HandleFunc("GET /metrics", s.metrics)
	mux.HandleFunc("GET /version", s.version)
	srv := &http.Server{Addr: os.Getenv("ADDR"), Handler: mux, ReadHeaderTimeout: 2 * time.Second,
		WriteTimeout: 10 * time.Second, IdleTimeout: time.Minute}
	if s.flaws["slowly"] {
		srv.ReadHeaderTimeout = 0 // The other two timeouts begin after the header, or after an answer.
	}
	stopped := make(chan struct{})
	go func() {
		term := make(chan os.Signal, 1)
		signal.Notify(term, syscall.SIGTERM)
		<-term
		if s.flaws["stop"] {
			srv.Close() // closes everything, also what's being answered
		} else {
			srv.Shutdown(context.Background())
		}
		close(stopped)
	}()
	if err := srv.ListenAndServe(); err != http.ErrServerClosed {
		s.log.Error("listen", "err", err)
		os.Exit(1)
	}
	<-stopped
}

func (s *service) load() {
	for {
		all := map[string]feature{}
		b, err := s.ask(context.Background(), "GET", "/", nil)
		if err == nil && json.Unmarshal(b, &all) == nil {
			s.flags.Store(&all)
			return
		}
		s.log.Error("loading the flags", "err", err)
		if s.flaws["once"] {
			return // "The next request will see that they're missing." None of them does.
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func (s *service) ask(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	url := "http://" + s.store + path
	if s.flaws["secret"] {
		url += "?key=" + s.key // An error of the HTTP client contains the whole URL.
	}
	req, err := http.NewRequestWithContext(ctx, method, url, strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+s.key)
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(resp.Body)
}

func (s *service) get(w http.ResponseWriter, r *http.Request) int {
	if all := s.flags.Load(); all != nil {
		if f, ok := (*all)[r.PathValue("key")]; ok {
			json.NewEncoder(w).Encode(f)
			return 200
		}
	}
	return 404
}

// room is how many writes may be here at the same time: 10 on their way, 20 waiting. Without it,
// the limit of 10 connections doesn't hold. Whoever gives up after a second frees a connection
// for the next one, and the store still works on the request that nobody waits for.
const room = 30

func (s *service) put(w http.ResponseWriter, r *http.Request) int {
	defer s.saving.Add(-1)
	if s.saving.Add(1) > room && !s.flaws["conns"] {
		return 503
	}
	if r.ContentLength > s.maxBody { // -1 if the sender doesn't say it
		return 413
	}
	if !s.flaws["body"] {
		r.Body = http.MaxBytesReader(w, r.Body, s.maxBody)
	}
	b, err := io.ReadAll(r.Body)
	if tooLong := new(http.MaxBytesError); errors.As(err, &tooLong) {
		return 413
	}
	var f *feature
	if err := json.Unmarshal(b, &f); err != nil || f == nil && !s.flaws["panic"] {
		return 400 // "null" is valid JSON, and leaves f at nil.
	}
	done := make(chan error, 1)
	if s.flaws["leak"] {
		done = make(chan error) // Without room, the sender waits for a receiver that has left.
	}
	save := func(ctx context.Context) error {
		f.Key = r.PathValue("key") // in a goroutine of its own, where nobody catches a panic
		b, _ := json.Marshal(f)
		if _, err := s.ask(ctx, "PUT", "/"+f.Key, b); err != nil {
			s.log.Error("saving", "flag", f.Key, "err", err)
			return err
		}
		s.apply(*f)
		return nil
	}
	if s.flaws["ack"] {
		go save(context.Background()) // "The store is reliable, and this is faster."
		return 204
	}
	go func() { done <- save(r.Context()) }()
	select {
	case err := <-done:
		if err != nil {
			return 503
		}
		return 204
	case <-r.Context().Done():
		return 499
	}
}

func (s *service) apply(f feature) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := map[string]feature{}
	if all := s.flags.Load(); all != nil {
		next = maps.Clone(*all)
	}
	next[f.Key] = f
	s.flags.Store(&next)
}

func (s *service) ready(w http.ResponseWriter, r *http.Request) {
	if s.flaws["ready"] {
		if _, err := s.ask(r.Context(), "GET", "/", nil); err != nil {
			w.WriteHeader(503) // on all instances at the same moment
		}
		return
	}
	if s.flags.Load() == nil && !s.flaws["early"] {
		w.WriteHeader(503)
	}
}

func (s *service) counted(h func(http.ResponseWriter, *http.Request) int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		code := h(w, r)
		if code != 200 {
			w.WriteHeader(code)
		}
		if s.flaws["uncounted"] && code >= 400 {
			return // In real code, it's a return in the middle of the handler, before the counter.
		}
		route := r.Pattern
		if s.flaws["labels"] {
			route = r.Method + " " + r.URL.Path
		}
		s.mu.Lock()
		s.counts[[2]string{route, strconv.Itoa(code)}]++
		s.mu.Unlock()
	}
}

func (s *service) metrics(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fmt.Fprintf(w, "go_goroutines %d\n", runtime.NumGoroutine())
	for k, n := range s.counts {
		fmt.Fprintf(w, "http_requests_total{route=%q,code=%q} %d\n", k[0], k[1], n)
	}
}

func (s *service) version(w http.ResponseWriter, _ *http.Request) {
	if s.flaws["version"] {
		fmt.Fprintln(w, "dev") // The build sets it, but not the one in the Dockerfile.
		return
	}
	path, _ := os.Executable()
	b, _ := os.ReadFile(path)
	fmt.Fprintf(w, "sha256:%x\n", sha256.Sum256(b))
}
