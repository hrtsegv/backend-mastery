// timeouts fires each net/http timeout on purpose and reports which one
// fired, after how long, and with what error. Every case uses an in-process
// server or an unreachable address, so it runs anywhere.
//
//	go run ./03-networking/timeouts
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"sync/atomic"
	"time"
)

func main() {
	fmt.Println("== server side ==")
	serverReadHeaderTimeout()
	serverIdleTimeout()

	fmt.Println("\n== client side ==")
	clientDialTimeout()
	clientResponseHeaderTimeout()
	clientTimeoutBody()
	clientIdleConnTimeout()
}

// A server with ReadHeaderTimeout=1s and a client that sends its headers one
// byte per 200 ms (a "slowloris"): the server closes the connection at ~1 s.
func serverReadHeaderTimeout() {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	srv := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.NotFoundHandler()}
	go srv.Serve(ln)
	defer srv.Close()

	c, _ := net.Dial("tcp", ln.Addr().String())
	start := time.Now()
	req := "GET / HTTP/1.1\r\nHost: x\r\nX-Slow: "
	var err error
	for _, b := range []byte(req + "aaaaaaaaaaaaaaaaaaaaaaaaaaaaa\r\n\r\n") {
		if _, err = c.Write([]byte{b}); err != nil {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if err == nil {
		_, err = c.Read(make([]byte, 1))
	}
	report("Server.ReadHeaderTimeout=1s vs a client sending 5 header bytes/s", start, err)
	c.Close()
}

// A server with IdleTimeout=1s: a kept-alive connection that sends nothing for
// 1.5 s finds itself closed on the next request.
func serverIdleTimeout() {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	srv := &http.Server{IdleTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") })}
	go srv.Serve(ln)
	defer srv.Close()

	c, _ := net.Dial("tcp", ln.Addr().String())
	c.Write([]byte("GET / HTTP/1.1\r\nHost: x\r\n\r\n"))
	buf := make([]byte, 4096)
	c.Read(buf) // first response, connection kept alive
	start := time.Now()
	time.Sleep(1500 * time.Millisecond)
	_, err := c.Read(buf) // the server has closed it: EOF
	report("Server.IdleTimeout=1s vs a connection idle for 1.5 s", start, err)
	c.Close()
}

// Dialing a blackhole with a 2 s dial timeout.
func clientDialTimeout() {
	tr := &http.Transport{DialContext: (&net.Dialer{Timeout: 2 * time.Second}).DialContext}
	client := &http.Client{Transport: tr}
	start := time.Now()
	_, err := client.Get("http://10.255.255.1/")
	report("Dialer.Timeout=2s vs a blackhole address", start, err)
}

// The server accepts and reads the request but takes 3 s to send headers;
// the client's ResponseHeaderTimeout is 1 s.
func clientResponseHeaderTimeout() {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(3 * time.Second)
		io.WriteString(w, "late")
	})}
	go srv.Serve(ln)
	defer srv.Close()
	client := &http.Client{Transport: &http.Transport{ResponseHeaderTimeout: time.Second}}
	start := time.Now()
	_, err := client.Get("http://" + ln.Addr().String())
	report("Transport.ResponseHeaderTimeout=1s vs a 3 s handler", start, err)
}

// Headers arrive at once but the body trickles: only Client.Timeout (or a
// request context) bounds the whole exchange.
func clientTimeoutBody() {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fl := w.(http.Flusher)
		for range 10 {
			io.WriteString(w, "chunk\n")
			fl.Flush()
			time.Sleep(500 * time.Millisecond)
		}
	})}
	go srv.Serve(ln)
	defer srv.Close()
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{ResponseHeaderTimeout: time.Second}}
	start := time.Now()
	resp, err := client.Get("http://" + ln.Addr().String())
	if err == nil {
		_, err = io.Copy(io.Discard, resp.Body) // headers were fine; the body is where time goes
		resp.Body.Close()
	}
	report("Client.Timeout=2s vs a body that streams for 5 s (headers were fast)", start, err)
}

// IdleConnTimeout=1s: after 1.5 s idle, the next request dials a new
// connection. Count dials to prove it.
func clientIdleConnTimeout() {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") })}
	go srv.Serve(ln)
	defer srv.Close()
	var dials atomic.Int32
	d := &net.Dialer{}
	tr := &http.Transport{IdleConnTimeout: time.Second, DialContext: func(ctx context.Context, n, a string) (net.Conn, error) {
		dials.Add(1)
		return d.DialContext(ctx, n, a)
	}}
	client := &http.Client{Transport: tr}
	get := func() {
		resp, _ := client.Get("http://" + ln.Addr().String())
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}
	get()
	get()
	fmt.Printf("   two quick requests: dials=%d (reused)\n", dials.Load())
	time.Sleep(1500 * time.Millisecond)
	get()
	fmt.Printf("   after 1.5 s idle:   dials=%d (Transport.IdleConnTimeout=1s closed it; re-dialed)\n", dials.Load())
}

func report(label string, start time.Time, err error) {
	fmt.Printf("%s\n   after %v: %v\n", label, time.Since(start).Round(10*time.Millisecond), err)
	var nerr net.Error
	if errors.As(err, &nerr) {
		fmt.Printf("   net.Error.Timeout()=%v\n", nerr.Timeout())
	}
	if errors.Is(err, os.ErrDeadlineExceeded) {
		fmt.Println("   is os.ErrDeadlineExceeded")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		fmt.Println("   is context.DeadlineExceeded")
	}
}
