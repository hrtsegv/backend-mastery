// Command unknownlab breaks one HTTP call in six places. It compares what the client
// learns with what the server did, and shows which requests net/http repeats by itself,
// and what a repetition hides. Real connections on localhost.
//
//	go run ./11-distributed-foundations/unknownlab      # about 10 s, no server needed
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

const (
	patience = 300 * time.Millisecond // the client's timeout
	slow     = 600 * time.Millisecond
)

// payments counts how often money was moved. The header "Fault" says what goes wrong.
type payments struct{ charged atomic.Int64 }

func (p *payments) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_, _ = io.Copy(io.Discard, r.Body)
	switch r.Header.Get("Fault") {
	case "crash before":
		hangUp(w)
	case "crash after":
		p.charged.Add(1)
		hangUp(w)
	case "answer lost":
		p.charged.Add(1)
		<-r.Context().Done()
	case "slow":
		time.Sleep(slow) // like most code, it doesn't notice that the caller has gone
		p.charged.Add(1)
	default:
		p.charged.Add(1)
		fmt.Fprintln(w, "paid")
	}
}

// hangUp closes the connection without an answer, as the kernel does for a process
// that has died.
func hangUp(w http.ResponseWriter) {
	conn, _, err := w.(http.Hijacker).Hijack()
	if err == nil {
		_ = conn.Close()
	}
}

// blackHole accepts connections and reads, but nobody ever sees the request.
func blackHole() (addr string, stop func()) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() { _, _ = io.Copy(io.Discard, c); _ = c.Close() }()
		}
	}()
	return l.Addr().String(), func() { _ = l.Close() }
}

// classify names the error in the way in which code can test for it.
func classify(err error) string {
	switch {
	case err == nil:
		return "200 OK"
	case errors.Is(err, context.DeadlineExceeded):
		return "context.DeadlineExceeded"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "syscall.ECONNREFUSED"
	case errors.Is(err, io.EOF):
		return "io.EOF"
	case errors.Is(err, syscall.ECONNRESET):
		return "syscall.ECONNRESET"
	}
	return err.Error()
}

// outcome is what a caller may conclude about the effect of a request.
type outcome string

const (
	done    outcome = "done"
	notDone outcome = "not done"
	unknown outcome = "unknown"
)

// outcomeOf is careful: whatever it can't prove is unknown. It doesn't look at the error,
// because client.Do may have repeated the request and returns only the last one.
func outcomeOf(resp *http.Response, err error, sent bool) outcome {
	if err != nil {
		if !sent {
			return notDone // no server can have seen the request
		}
		return unknown
	}
	switch {
	case resp.StatusCode < 300:
		return done
	case resp.StatusCode < 500 && resp.StatusCode != http.StatusRequestTimeout:
		return notDone // refused. The server has to promise that, so read its documentation
	}
	return unknown // 500, 502, 504: somebody on the way has failed, at any point
}

// watch sets sent as soon as any attempt of a request has written its headers.
func watch(ctx context.Context, sent *atomic.Bool) context.Context {
	return httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		WroteHeaders: func() { sent.Store(true) },
	})
}

func main() {
	p := &payments{}
	server := httptest.NewServer(p)
	defer server.Close()
	hole, stop := blackHole()
	defer stop()
	closed, stopClosed := blackHole()
	stopClosed() // now nobody listens at this address

	fmt.Printf("1. One payment, a client that waits for %v, six places to fail\n", patience)
	fmt.Printf("   %-40s %-26s %-11s %8s %8s\n", "what really happened", "what the client sees", "conclusion", "charged", "later")
	for _, c := range []struct{ name, url, fault string }{
		{"everything works", server.URL, ""},
		{"nobody listens", "http://" + closed, ""},
		{"the request is lost on the way", "http://" + hole, ""},
		{"the server dies before it charges", server.URL, "crash before"},
		{"the server dies after it has charged", server.URL, "crash after"},
		{"it has charged, and the answer is lost", server.URL, "answer lost"},
		{"it is slow, and charges later", server.URL, "slow"},
	} {
		p.charged.Store(0)
		client := &http.Client{Transport: &http.Transport{}}
		ctx, cancel := context.WithTimeout(context.Background(), patience)
		var sent atomic.Bool
		req, _ := http.NewRequestWithContext(watch(ctx, &sent), "POST", c.url, strings.NewReader("amount=100"))
		req.Header.Set("Fault", c.fault)
		resp, err := client.Do(req)
		conclusion := outcomeOf(resp, err, sent.Load())
		if err == nil {
			_ = resp.Body.Close()
		}
		cancel()
		then := p.charged.Load()
		time.Sleep(time.Second)
		fmt.Printf("   %-40s %-26s %-11s %8d %8d\n", c.name, classify(err), conclusion, then, p.charged.Load())
		client.CloseIdleConnections()
	}

	fmt.Println("\n2. The server does its work and hangs up without an answer. The code calls client.Do once.")
	fmt.Printf("   %-42s %-28s %16s\n", "request, on a connection that was used before", "what the client sees", "executed")
	for _, c := range []struct {
		name, method string
		key          bool
	}{
		{"GET", "GET", false}, {"POST", "POST", false}, {"POST with an Idempotency-Key header", "POST", true}, {"DELETE", "DELETE", false},
	} {
		client := &http.Client{Transport: &http.Transport{}}
		if resp, err := client.Get(server.URL); err == nil { // open the connection
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
		}
		p.charged.Store(0)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		var body io.Reader
		if c.method == "POST" {
			body = strings.NewReader("amount=100")
		}
		req, _ := http.NewRequestWithContext(ctx, c.method, server.URL, body)
		req.Header.Set("Fault", "crash after")
		if c.key {
			req.Header.Set("Idempotency-Key", "order-17")
		}
		_, err := client.Do(req)
		cancel()
		fmt.Printf("   %-42s %-28s %16d\n", c.name, classify(err), p.charged.Load())
		client.CloseIdleConnections()
	}

	fmt.Println("\n3. The same, but the whole server is gone afterwards. The error belongs to the repetition.")
	fmt.Printf("   %-42s %-28s %-11s %8s\n", "request, on a connection that was used before", "what the client sees", "conclusion", "executed")
	for _, c := range []struct {
		name, method, key string
	}{
		{"GET", "GET", ""}, {"POST", "POST", ""}, {"POST with an Idempotency-Key header", "POST", "order-17"},
	} {
		addr, executed := dyingServer()
		client := &http.Client{Transport: &http.Transport{}}
		if resp, err := client.Get(addr + "/open"); err == nil { // open the connection
			_ = resp.Body.Close()
		}
		var sent atomic.Bool
		req, _ := http.NewRequestWithContext(watch(context.Background(), &sent), c.method, addr, nil)
		if c.key != "" {
			req.Header.Set("Idempotency-Key", c.key)
		}
		resp, err := client.Do(req)
		fmt.Printf("   %-42s %-28s %-11s %8d\n", c.name, classify(err), outcomeOf(resp, err, sent.Load()), executed.Load())
		client.CloseIdleConnections()
	}
}

// dyingServer does the work of one request, and then it dies: first nobody listens any
// more, then the connection breaks. Its address stays free for the rest of the lab.
func dyingServer() (url string, executed *atomic.Int64) {
	executed = new(atomic.Int64)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/open" {
			return
		}
		executed.Add(1)
		_ = l.Close()
		hangUp(w)
	})}
	go func() { _ = server.Serve(l) }()
	return "http://" + l.Addr().String(), executed
}
