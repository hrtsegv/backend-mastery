// idletrap reproduces the idle-timeout mismatch: the server (or a load
// balancer in front of it) closes idle connections after 1 s; the client
// keeps them for 90 s and reuses one that is already dead. Go's transport
// silently retries idempotent requests on a dead reused connection; a POST
// with a body gets the error.
//
//	go run ./03-networking/idletrap
package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

func main() {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	srv := &http.Server{IdleTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		io.WriteString(w, "ok")
	})}
	go srv.Serve(ln)
	url := "http://" + ln.Addr().String() + "/"

	var dials atomic.Int32
	d := &net.Dialer{}
	tr := &http.Transport{IdleConnTimeout: 90 * time.Second, DialContext: func(ctx context.Context, n, a string) (net.Conn, error) {
		dials.Add(1)
		return d.DialContext(ctx, n, a)
	}}
	client := &http.Client{Transport: tr}

	do := func(method string) error {
		var body io.Reader
		if method == "POST" {
			body = strings.NewReader(`{"amount": 100}`)
		}
		req, _ := http.NewRequest(method, url, body)
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return nil
	}

	fmt.Println("server IdleTimeout=1s; client IdleConnTimeout=90s; requests 1.5 s apart reuse a connection the server already closed")
	for i, method := range []string{"GET", "GET", "POST", "POST"} {
		if i > 0 {
			time.Sleep(1500 * time.Millisecond)
		}
		before := dials.Load()
		err := do(method)
		fmt.Printf("%-4s #%d: err=%-60v dials this request=%d\n", method, i+1, err, dials.Load()-before)
	}
}
