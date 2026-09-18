// h2 compares 200 parallel requests over HTTP/1.1 (many connections) with
// the same over HTTP/2 (one multiplexed connection), against an in-process
// TLS server, with a little latency to make the difference visible:
//
//	tc qdisc add dev lo root netem delay 5ms
//	go run ./03-networking/h2
//	tc qdisc del dev lo root
package main

import (
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"time"
)

func main() {
	var conns atomic.Int32
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(20 * time.Millisecond) // a "backend call"
		fmt.Fprintf(w, "%s ok\n", r.Proto)
	})
	srv := httptest.NewUnstartedServer(h)
	srv.EnableHTTP2 = true
	srv.Config.ConnState = func(c net.Conn, s http.ConnState) {
		if s == http.StateNew {
			conns.Add(1)
		}
	}
	srv.StartTLS()
	defer srv.Close()

	for _, useH2 := range []bool{false, true} {
		conns.Store(0)
		tr := &http.Transport{
			TLSClientConfig:     &tls.Config{InsecureSkipVerify: true},
			ForceAttemptHTTP2:   useH2,
			MaxIdleConnsPerHost: 200,
		}
		if !useH2 {
			tr.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{} // disable h2 negotiation
		}
		client := &http.Client{Transport: tr}

		// Warm-up: one request so the transport learns (via ALPN) whether the
		// host is h2 before the burst. Without this, a cold h2 pool dials one
		// connection per concurrent request because it does not yet know they
		// can share one — a real connection-storm behavior in its own right.
		if resp, err := client.Get(srv.URL); err == nil {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}
		conns.Store(0)

		const parallel, rounds = 200, 3
		var wg sync.WaitGroup
		var proto string
		start := time.Now()
		for range rounds {
			for range parallel {
				wg.Go(func() {
					resp, err := client.Get(srv.URL)
					if err != nil {
						fmt.Println("error:", err)
						return
					}
					b, _ := io.ReadAll(resp.Body)
					resp.Body.Close()
					proto = string(b[:8])
				})
			}
			wg.Wait()
		}
		el := time.Since(start)
		fmt.Printf("%-9s %d requests (%d parallel × %d rounds): %v, %d TCP connections opened (after warm-up)\n",
			proto, parallel*rounds, parallel, rounds, el.Round(time.Millisecond), conns.Load())
		tr.CloseIdleConnections()
	}
}
