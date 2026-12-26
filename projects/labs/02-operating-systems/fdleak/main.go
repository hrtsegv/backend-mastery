//go:build linux

// fdleak runs an HTTP server and a client that forgets to close response
// bodies, under a low descriptor limit, and shows what each side looks like
// when descriptors run out.
//
//	go run ./02-operating-systems/fdleak
//
// With -rescue it leaks 20 responses under three conditions instead, and shows
// what closes the connections: a timeout or a cancelled context does, and the
// garbage collector does not. It takes about 9 seconds.
//
//	go run ./02-operating-systems/fdleak -rescue
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"runtime"
	"syscall"
	"time"
)

func main() {
	showRescue := flag.Bool("rescue", false, "show what closes a leaked connection")
	flag.Parse()
	if *showRescue {
		rescue()
		return
	}
	var lim syscall.Rlimit
	syscall.Getrlimit(syscall.RLIMIT_NOFILE, &lim)
	lim.Cur = 64
	syscall.Setrlimit(syscall.RLIMIT_NOFILE, &lim)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "ok\n")
	})}
	srv.ErrorLog = log.New(os.Stdout, "server: ", 0)
	go srv.Serve(ln)
	url := "http://" + ln.Addr().String() + "/"

	// Disable keep-alive reuse so every request needs a fresh connection —
	// and never read or close the body, so the connection is never returned.
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 2 * time.Second}
	for i := 1; ; i++ {
		resp, err := client.Get(url)
		if err != nil {
			fmt.Printf("request %d failed: %v\n", i, err)
			break
		}
		_ = resp // FLAWED: do not copy — resp.Body is never closed
		if i%10 == 0 {
			fmt.Printf("request %3d ok; open descriptors: %d\n", i, countFDs())
		}
	}
	fmt.Println("open descriptors now:", countFDs())
	time.Sleep(1500 * time.Millisecond) // let the server log its accept errors
}

// rescue leaks 20 responses per condition and counts the descriptors that stay
// open. Keep-alive is off, so the server closes its own end after each response
// and only the client's descriptors are left to count.
func rescue() {
	const leaks = 20
	background := func() (context.Context, context.CancelFunc) {
		return context.Background(), func() {}
	}
	cancelled := func() (context.Context, context.CancelFunc) {
		return context.WithCancel(context.Background())
	}
	fmt.Printf("%d responses never closed; client descriptors still open:\n", leaks)
	fmt.Printf("%-38s %8s %14s %14s\n", "", "at once", "after 5 GCs", "2.5 s later")
	for _, c := range []struct {
		name    string
		timeout time.Duration
		ctx     func() (context.Context, context.CancelFunc)
	}{
		{"no timeout, context.Background()", 0, background},
		{"Client.Timeout of 2 s", 2 * time.Second, background},
		{"the caller cancels its context", 0, cancelled},
	} {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			panic(err)
		}
		srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, "ok\n")
		})}
		go srv.Serve(ln)
		client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: c.timeout}
		time.Sleep(50 * time.Millisecond)
		base := countFDs()
		for range leaks {
			ctx, cancel := c.ctx()
			req, err := http.NewRequestWithContext(ctx, "GET", "http://"+ln.Addr().String(), nil)
			if err != nil {
				panic(err)
			}
			resp, err := client.Do(req)
			if err != nil {
				panic(err)
			}
			_ = resp // FLAWED: do not copy — resp.Body is never closed
			cancel() // what a handler's return does to r.Context()
		}
		time.Sleep(100 * time.Millisecond)
		atOnce := countFDs() - base
		for range 5 {
			runtime.GC()
			time.Sleep(20 * time.Millisecond)
		}
		afterGC := countFDs() - base
		time.Sleep(2500 * time.Millisecond)
		fmt.Printf("%-38s %8d %14d %14d\n", c.name, atOnce, afterGC, countFDs()-base)
		srv.Close()
	}
}

func countFDs() int {
	e, _ := os.ReadDir("/proc/self/fd")
	return len(e)
}
