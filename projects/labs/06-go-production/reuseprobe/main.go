// reuseprobe: what a cancelled request costs the connection pool.
//
// prodlab's hardened variant dialled its dependency more often than the naive
// one did, which looks backwards: it is the variant with a sized pool. This
// isolates the mechanism. Fifty sequential requests go to one server over a
// transport that is allowed to keep an idle connection, and the only variable
// is whether the per-request deadline outlasts the handler.
//
// Run:
//
//	go run ./06-go-production/reuseprobe
package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync/atomic"
	"time"
)

const (
	requests     = 50
	handlerDelay = 100 * time.Millisecond
)

type countingListener struct {
	net.Listener
	n *atomic.Int64
}

func (l countingListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err == nil {
		l.n.Add(1)
	}
	return c, err
}

func run(timeout time.Duration) (dials, ok int) {
	var accepts atomic.Int64
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(handlerDelay):
		case <-r.Context().Done():
			return
		}
		w.Write([]byte("ok"))
	})}
	go srv.Serve(countingListener{Listener: ln, n: &accepts})
	defer srv.Close()

	// One idle connection is enough for perfect reuse: the requests are
	// sequential, so at most one connection is ever in use.
	client := &http.Client{Transport: &http.Transport{
		MaxIdleConns:        8,
		MaxIdleConnsPerHost: 8,
	}}
	url := "http://" + ln.Addr().String() + "/"

	for i := 0; i < requests; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		resp, err := client.Do(req)
		if err == nil {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			ok++
		}
		cancel()
	}
	return int(accepts.Load()), ok
}

func main() {
	fmt.Printf("%d sequential requests, handler takes %s, one host, idle connections allowed\n\n",
		requests, handlerDelay)
	for _, tc := range []struct {
		name    string
		timeout time.Duration
	}{
		{"deadline outlasts the handler", 500 * time.Millisecond},
		{"deadline expires mid-request", 50 * time.Millisecond},
	} {
		dials, ok := run(tc.timeout)
		fmt.Printf("%-30s timeout %-6s -> %2d succeeded, %2d connections dialled\n",
			tc.name, tc.timeout, ok, dials)
	}
}
