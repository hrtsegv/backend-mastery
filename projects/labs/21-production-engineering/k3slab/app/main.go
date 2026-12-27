// App is a small server that behaves well or badly when it's stopped, and the client that counts
// what goes wrong. K3slab builds it and runs it in the cluster.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "load" {
		load(os.Args[2], os.Args[3] == "keepalive", number(os.Args[4]), number(os.Args[5]))
		return
	}
	serve()
}

func number(s string) int { n, _ := strconv.Atoi(s); return n }

func env(name string) int { return number(os.Getenv(name)) }

// serve answers each request after WORK milliseconds with its version. ON_TERM says what it does
// when it's asked to stop: nothing special (""), "shutdown" at once, or "wait" for WAIT seconds
// first and serve on, as if nothing had happened.
//
// LIMIT is a setting. It comes from the environment, or from the file /etc/app/LIMIT, which is
// read again and again. With 0, the program doesn't start. But a running one takes it as it is.
func serve() {
	start := time.Now()
	mux := http.NewServeMux()
	limit := func() string {
		if b, err := os.ReadFile("/etc/app/LIMIT"); err == nil {
			return string(b)
		}
		return os.Getenv("LIMIT")
	}
	var now atomic.Value
	now.Store(limit())
	if now.Load() == "0" {
		fmt.Println("LIMIT is 0, must be at least 1")
		os.Exit(1)
	}
	go func() {
		for range time.Tick(100 * time.Millisecond) {
			if l := limit(); l != now.Load() {
				now.Store(l)
				fmt.Printf("LIMIT %s %d\n", l, time.Now().UnixMilli())
			}
		}
	}()
	var mu sync.Mutex
	var term time.Time
	last := map[string]time.Time{} // by kind of client
	mux.HandleFunc("/ready", func(w http.ResponseWriter, _ *http.Request) {
		if os.Getenv("NEVER_READY") != "" || time.Since(start) < time.Duration(env("READY_AFTER"))*time.Second {
			w.WriteHeader(503)
		}
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		last[r.Header.Get("Client")] = time.Now()
		mu.Unlock()
		if now.Load() == "0" {
			http.Error(w, "too many requests", 503)
			return
		}
		time.Sleep(time.Duration(env("WORK")) * time.Millisecond)
		fmt.Fprint(w, os.Getenv("VERSION"))
	})
	if n := env("DIE_AFTER"); n > 0 {
		time.AfterFunc(time.Duration(n)*time.Second, func() { fmt.Println("out of memory, or so"); os.Exit(1) })
	}
	srv := &http.Server{Addr: ":8080", Handler: mux}
	done := make(chan struct{})
	if how := os.Getenv("ON_TERM"); how != "" {
		go func() {
			c := make(chan os.Signal, 1)
			signal.Notify(c, syscall.SIGTERM)
			<-c
			mu.Lock()
			term = time.Now()
			mu.Unlock()
			if how == "wait" {
				time.Sleep(time.Duration(env("WAIT")) * time.Second)
			}
			srv.Shutdown(context.Background())
			mu.Lock()
			for kind, at := range last { // How long after the signal did the last request arrive?
				fmt.Printf("LAST %s %d\n", kind, at.Sub(term).Milliseconds())
			}
			mu.Unlock()
			close(done)
		}()
	}
	if err := srv.ListenAndServe(); err != http.ErrServerClosed {
		fmt.Println(err)
		os.Exit(1)
	}
	<-done
}

// Second is what the client saw during one second.
type Second struct {
	OK     map[string]int // by version
	Failed map[string]int // by kind of error
}

// load sends rate requests per second, each at its time, whether or not the earlier ones have
// been answered. It prints one line of JSON for each second, as soon as it's complete.
func load(url string, keepalive bool, rate, seconds int) {
	tr := &http.Transport{DisableKeepAlives: !keepalive, MaxIdleConnsPerHost: 200}
	client := &http.Client{Transport: tr, Timeout: 5 * time.Second}
	all := make([]Second, seconds)
	for i := range all {
		all[i] = Second{map[string]int{}, map[string]int{}}
	}
	var mu sync.Mutex
	open := make([]sync.WaitGroup, seconds)
	for i := range open {
		open[i].Add(rate)
	}
	printed := make(chan struct{})
	go func() {
		for i := range open {
			open[i].Wait()
			json.NewEncoder(os.Stdout).Encode(all[i])
		}
		close(printed)
	}()
	start := time.Now()
	for i := range rate * seconds {
		at := time.Duration(i) * time.Second / time.Duration(rate)
		time.Sleep(time.Until(start.Add(at)))
		go func() {
			defer open[i/rate].Done()
			// A POST isn't repeated by Go's client if a connection breaks. A GET would be.
			req, _ := http.NewRequest("POST", url, strings.NewReader("x"))
			req.Header.Set("Client", os.Args[3])
			resp, err := client.Do(req)
			version := ""
			if err == nil {
				var b []byte
				b, err = io.ReadAll(resp.Body)
				resp.Body.Close()
				version = string(b)
				if err == nil && resp.StatusCode != 200 {
					err = errors.New(strconv.Itoa(resp.StatusCode))
				}
			}
			mu.Lock()
			defer mu.Unlock()
			s := all[i/rate]
			if err == nil {
				s.OK[version]++
			} else {
				s.Failed[kind(err)]++
			}
		}()
	}
	<-printed
}

func kind(err error) string {
	switch {
	case errors.Is(err, syscall.ECONNREFUSED):
		return "refused"
	case errors.Is(err, syscall.ECONNRESET):
		return "reset"
	case errors.Is(err, io.EOF):
		return "closed"
	case errors.Is(err, context.DeadlineExceeded) || os.IsTimeout(err):
		return "timeout"
	}
	return err.Error()
}
