// httplab: what each net/http server timeout protects against, what none of
// them protect against, and how the Go 1.22+ router decides precedence.
//
//	go run ./06-go-production/httplab
//
// Sections:
//  1. held connections: what 200 stalled clients cost a Go server, with and
//     without ReadHeaderTimeout.
//  2. the timeout matrix: four misbehaving clients against each timeout.
//  3. whether a server timeout stops the handler (it does not stop the work).
//  4. ServeMux pattern precedence, decided by the router rather than by reading
//     the documentation.
//  5. middleware order: what the access log says about a handler that panics.
package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"time"
)

func main() {
	heldConnections()
	timeoutMatrix()
	handlerKeepsRunning()
	routerPrecedence()
	middlewareOrder()
}

func fdCount() int {
	ents, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		return -1
	}
	return len(ents)
}

// ------------------------------------------------- 1. stalled connections

// stall opens a connection, sends a request line and one header, then stops --
// never sending the blank line that ends the header block.
func stall(addr string) (net.Conn, error) {
	c, err := net.Dial("tcp", addr)
	if err != nil {
		return nil, err
	}
	_, err = c.Write([]byte("GET / HTTP/1.1\r\nHost: x\r\nX-Pad: 1"))
	if err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

func heldConnections() {
	fmt.Println("=== 1. what 200 stalled clients cost (header never completed) ===")
	const n = 200

	for _, withTimeout := range []bool{false, true} {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			panic(err)
		}
		srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte("ok"))
		})}
		label := "ReadHeaderTimeout unset"
		if withTimeout {
			srv.ReadHeaderTimeout = 500 * time.Millisecond
			label = "ReadHeaderTimeout 500ms"
		}
		go srv.Serve(ln)
		addr := ln.Addr().String()

		base, baseFD := runtime.NumGoroutine(), fdCount()
		conns := make([]net.Conn, 0, n)
		for i := 0; i < n; i++ {
			if c, err := stall(addr); err == nil {
				conns = append(conns, c)
			}
		}
		time.Sleep(200 * time.Millisecond) // let the server accept them all
		heldG, heldFD := runtime.NumGoroutine(), fdCount()

		// A well-behaved client, while those are held.
		client := &http.Client{Timeout: 2 * time.Second}
		start := time.Now()
		resp, err := client.Get("http://" + addr + "/")
		lat := time.Since(start)
		status := "error: " + fmt.Sprint(err)
		if err == nil {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			status = fmt.Sprintf("%d in %s", resp.StatusCode, lat.Round(time.Millisecond))
		}

		time.Sleep(900 * time.Millisecond) // past the timeout, if there is one
		afterG, afterFD := runtime.NumGoroutine(), fdCount()

		fmt.Printf("  %-24s goroutines %d -> %d (held) -> %d (after 1s); fds %d -> %d -> %d\n",
			label, base, heldG, afterG, baseFD, heldFD, afterFD)
		fmt.Printf("  %-24s of the %d new descriptors, %d are the clients' own ends, in the same process\n",
			"", heldFD-baseFD, len(conns))
		fmt.Printf("  %-24s a normal request meanwhile: %s\n", "", status)

		for _, c := range conns {
			c.Close()
		}
		srv.Close()
	}
	fmt.Println("  Go serves each connection on its own goroutine, so stalled clients cost")
	fmt.Println("  one goroutine and one descriptor each rather than a queue slot: the server stays")
	fmt.Println("  responsive and leaks resources instead. The descriptor limit is the wall.")
	fmt.Println()
}

// ------------------------------------------------------ 2. timeout matrix

type clientBehaviour struct {
	name string
	// run drives one misbehaving client and reports what it observed.
	run func(addr string) string
}

// slowHeader never finishes the header block.
func slowHeader(addr string) string {
	c, err := net.Dial("tcp", addr)
	if err != nil {
		return "dial: " + err.Error()
	}
	defer c.Close()
	c.Write([]byte("GET /ok HTTP/1.1\r\nHost: x\r\nX-Pad: 1"))
	return readUntilClose(c, 3*time.Second)
}

// slowBody sends complete headers and then dribbles the body.
func slowBody(addr string) string {
	c, err := net.Dial("tcp", addr)
	if err != nil {
		return "dial: " + err.Error()
	}
	defer c.Close()
	c.Write([]byte("POST /ok HTTP/1.1\r\nHost: x\r\nContent-Length: 100\r\n\r\n"))
	go func() {
		for i := 0; i < 100; i++ {
			if _, err := c.Write([]byte("x")); err != nil {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()
	return readUntilClose(c, 3*time.Second)
}

// stalledReader asks for a large response and then stops reading for two
// seconds, which is what forces the server's writes to block once the socket
// buffers are full.
func stalledReader(addr string) string {
	c, err := net.Dial("tcp", addr)
	if err != nil {
		return "dial: " + err.Error()
	}
	defer c.Close()
	c.Write([]byte("GET /big HTTP/1.1\r\nHost: x\r\n\r\n"))
	start := time.Now()
	time.Sleep(2 * time.Second) // stop reading: the server's writes back up

	buf := make([]byte, 64*1024)
	total := 0
	for {
		c.SetReadDeadline(time.Now().Add(10 * time.Second))
		n, err := c.Read(buf)
		total += n
		if err != nil {
			return fmt.Sprintf("%s after %s, got %.1f MB of 32 MB", trim(err),
				time.Since(start).Round(100*time.Millisecond), float64(total)/(1<<20))
		}
		if total >= 32<<20 {
			return fmt.Sprintf("received all 32 MB in %s", time.Since(start).Round(100*time.Millisecond))
		}
	}
}

// idleKeepAlive completes one request then holds the connection open, idle.
func idleKeepAlive(addr string) string {
	c, err := net.Dial("tcp", addr)
	if err != nil {
		return "dial: " + err.Error()
	}
	defer c.Close()
	req, _ := http.NewRequest(http.MethodGet, "http://x/ok", nil)
	c.Write([]byte("GET /ok HTTP/1.1\r\nHost: x\r\n\r\n"))
	br := bufio.NewReader(c)
	// Consume the first response in full, so the connection is genuinely idle
	// rather than holding unread bytes.
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		return "first response: " + trim(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	start := time.Now()
	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, err = br.ReadByte() // wait for the server to close an idle connection
	return fmt.Sprintf("%s after %s", trim(err), time.Since(start).Round(100*time.Millisecond))
}

func readUntilClose(c net.Conn, max time.Duration) string {
	start := time.Now()
	c.SetReadDeadline(time.Now().Add(max))
	buf := make([]byte, 512)
	n, err := c.Read(buf)
	if err != nil {
		return fmt.Sprintf("%v after %s", trim(err), time.Since(start).Round(100*time.Millisecond))
	}
	// Report the status line and, if present, the body -- the body is where the
	// handler says whether it noticed the truncation.
	text := string(buf[:n])
	first, rest, _ := strings.Cut(text, "\r\n")
	summary := first
	if i := strings.Index(rest, "\r\n\r\n"); i >= 0 {
		if body := strings.TrimSpace(rest[i+4:]); body != "" {
			summary += " | " + body
		}
	}
	return fmt.Sprintf("%q after %s", summary, time.Since(start).Round(100*time.Millisecond))
}

func trim(err error) string {
	if err == nil {
		return "no error (connection still open)"
	}
	s := err.Error()
	if i := strings.LastIndex(s, ": "); i >= 0 {
		s = s[i+2:]
	}
	return s
}

func timeoutMatrix() {
	fmt.Println("=== 2. which timeout stops which misbehaving client ===")

	mux := http.NewServeMux()
	// This handler does what most handlers do with a body read error: ignores
	// it. The response reports what it ignored, so the matrix can show it.
	mux.HandleFunc("/ok", func(w http.ResponseWriter, r *http.Request) {
		n, err := io.Copy(io.Discard, r.Body)
		fmt.Fprintf(w, "ok body=%d err=%v", n, err)
	})
	mux.HandleFunc("/big", func(w http.ResponseWriter, r *http.Request) {
		// 32 MB. It has to exceed the socket buffers, which autotune to several
		// megabytes on loopback -- a smaller response is absorbed entirely and
		// the server never blocks, so WriteTimeout never has anything to bite.
		chunk := strings.Repeat("y", 4096)
		for i := 0; i < 8192; i++ {
			if _, err := io.WriteString(w, chunk); err != nil {
				return
			}
		}
	})

	configs := []struct {
		name  string
		apply func(*http.Server)
	}{
		{"no timeouts (the default)", func(s *http.Server) {}},
		{"ReadHeaderTimeout 500ms", func(s *http.Server) { s.ReadHeaderTimeout = 500 * time.Millisecond }},
		{"ReadTimeout 500ms", func(s *http.Server) { s.ReadTimeout = 500 * time.Millisecond }},
		{"WriteTimeout 500ms", func(s *http.Server) { s.WriteTimeout = 500 * time.Millisecond }},
		{"IdleTimeout 500ms", func(s *http.Server) { s.IdleTimeout = 500 * time.Millisecond }},
	}
	clients := []clientBehaviour{
		{"slow header", slowHeader},
		{"slow body", slowBody},
		{"client stops reading", stalledReader},
		{"idle keep-alive", idleKeepAlive},
	}

	for _, cfg := range configs {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			panic(err)
		}
		srv := &http.Server{Handler: mux}
		cfg.apply(srv)
		go srv.Serve(ln)
		addr := ln.Addr().String()

		fmt.Printf("  %s\n", cfg.name)
		for _, cl := range clients {
			fmt.Printf("    %-22s %s\n", cl.name+":", cl.run(addr))
		}
		srv.Close()
	}
	fmt.Println()
}

// ------------------------------------- 3. a timeout does not stop the handler

func handlerKeepsRunning() {
	fmt.Println("=== 3. does a server timeout stop the handler? ===")

	var (
		handlerRan   atomic.Int64
		writeErr     atomic.Value
		ctxCancelled atomic.Bool
		finished     = make(chan struct{})
	)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	srv := &http.Server{
		WriteTimeout: 300 * time.Millisecond,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer close(finished)
			// The handler takes far longer than WriteTimeout, doing real work.
			for i := 0; i < 20; i++ {
				time.Sleep(50 * time.Millisecond)
				handlerRan.Add(1)
			}
			ctxCancelled.Store(r.Context().Err() != nil)
			_, err := w.Write([]byte("done"))
			if err != nil {
				writeErr.Store(err.Error())
			} else {
				writeErr.Store("nil")
			}
		}),
	}
	go srv.Serve(ln)

	client := &http.Client{Timeout: 2 * time.Second}
	start := time.Now()
	resp, err := client.Get("http://" + ln.Addr().String() + "/")
	clientSaw := "error: " + fmt.Sprint(err)
	if err == nil {
		b, rerr := io.ReadAll(resp.Body)
		resp.Body.Close()
		clientSaw = fmt.Sprintf("%d, body %q, read err %v", resp.StatusCode, b, rerr)
	}
	fmt.Printf("  WriteTimeout 300ms, handler needs 1s\n")
	fmt.Printf("    client after %s: %s\n", time.Since(start).Round(10*time.Millisecond), clientSaw)

	<-finished
	fmt.Printf("    handler: ran all %d steps to completion; r.Context() cancelled: %t; its Write returned: %v\n",
		handlerRan.Load(), ctxCancelled.Load(), writeErr.Load())
	fmt.Println("    A server timeout bounds the connection, not the work. Only a deadline the")
	fmt.Println("    handler itself honours stops the work (chapter 1's hardened variant).")
	srv.Close()
	fmt.Println()
}

// ------------------------------------------------- 4. ServeMux precedence

func routerPrecedence() {
	fmt.Println("=== 4. ServeMux pattern precedence (Go 1.22+) ===")

	patterns := []string{
		"/items/{id}",
		"/items/special",
		"/items/{id}/detail",
		"POST /items/{id}/pay",
		"/items/{path...}",
	}
	mux := http.NewServeMux()
	for _, p := range patterns {
		p := p
		mux.HandleFunc(p, func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, p)
		})
	}

	requests := []struct{ method, path string }{
		{"GET", "/items/42"},
		{"DELETE", "/items/42"},
		{"GET", "/items/special"},
		{"GET", "/items/42/detail"},
		{"POST", "/items/42/pay"},
		{"GET", "/items/42/pay"},
		{"GET", "/items/a/b/c"},
	}

	fmt.Printf("    registered: %s\n", strings.Join(patterns, "  "))
	for _, rq := range requests {
		req, _ := http.NewRequestWithContext(context.Background(), rq.method, "http://x"+rq.path, nil)
		h, pattern := mux.Handler(req)
		_ = h
		if pattern == "" {
			pattern = "(no match)"
		}
		fmt.Printf("    %-6s %-18s -> %s\n", rq.method, rq.path, pattern)
	}
	fmt.Println("    The most specific pattern wins, independent of registration order.")

	// A path that exists under another method.
	only := http.NewServeMux()
	only.HandleFunc("GET /orders/{id}", func(http.ResponseWriter, *http.Request) {})
	rec := httptest.NewRecorder()
	only.ServeHTTP(rec, httptest.NewRequest("DELETE", "/orders/7", nil))
	fmt.Printf("    only GET /orders/{id} registered, DELETE /orders/7 -> %d, Allow: %s\n",
		rec.Code, rec.Header().Get("Allow"))

	// A pattern set that is ambiguous is rejected when it is registered, not
	// resolved arbitrarily at request time.
	fmt.Println("    registering an ambiguous pair on purpose:")
	func() {
		defer func() {
			if r := recover(); r != nil {
				msg := fmt.Sprint(r)
				if i := strings.Index(msg, "):"); i >= 0 {
					msg = msg[:6] + "..." + msg[i+1:]
				}
				for _, l := range strings.Split(strings.TrimSpace(msg), "\n") {
					fmt.Printf("      %s\n", strings.TrimSpace(l))
				}
			}
		}()
		m := http.NewServeMux()
		m.HandleFunc("/items/special", func(http.ResponseWriter, *http.Request) {})
		m.HandleFunc("GET /items/{id}", func(http.ResponseWriter, *http.Request) {})
	}()
	fmt.Println()
}

// ------------------------------------------------- 5. middleware order

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func middlewareOrder() {
	fmt.Println("=== 5. a panicking handler, and what the access log says ===")

	var line string
	logging := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(sw, r)
			line = fmt.Sprintf("status=%d", sw.status)
		})
	}
	deferred := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
			defer func() { line = fmt.Sprintf("status=%d", sw.status) }()
			next.ServeHTTP(sw, r)
		})
	}
	recoverer := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if recover() != nil {
					w.WriteHeader(http.StatusInternalServerError)
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
	boom := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("nil map") })

	for _, tc := range []struct {
		name string
		h    http.Handler
	}{
		{"recover(log(handler))", recoverer(logging(boom))},
		{"recover(log(handler)), log in a defer", recoverer(deferred(boom))},
		{"log(recover(handler))", logging(recoverer(boom))},
	} {
		line = "(no line)"
		rec := httptest.NewRecorder()
		tc.h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
		fmt.Printf("    %-40s client gets %d, access log: %s\n", tc.name, rec.Code, line)
	}
	fmt.Println()
}
