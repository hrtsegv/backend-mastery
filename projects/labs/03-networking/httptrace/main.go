// httptrace prints the timeline of an HTTPS request from a Go client using
// net/http/httptrace: DNS, connect, TLS handshake, first byte, done — first
// on a fresh connection, then on a reused one. The server is in-process with
// a self-signed certificate, so every number is local machinery, not the
// internet.
//
//	go run ./03-networking/httptrace
//	go run ./03-networking/httptrace -url https://example.com/
package main

import (
	"context"
	"crypto/tls"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"time"
)

func main() {
	url := flag.String("url", "", "URL to fetch (default: an in-process TLS server)")
	flag.Parse()

	client := &http.Client{Transport: &http.Transport{
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true}, // self-signed test cert
		ForceAttemptHTTP2: false,                                 // keep it HTTP/1.1 for this trace
	}}
	if *url == "" {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(3 * time.Millisecond) // pretend to do work
			io.WriteString(w, "hello\n")
		}))
		defer srv.Close()
		*url = srv.URL + "/"
	}

	for i, label := range []string{"fresh connection", "reused connection"} {
		fmt.Printf("=== request %d: %s ===\n", i+1, label)
		trace(client, *url)
		fmt.Println()
	}
}

func trace(client *http.Client, url string) {
	start := time.Now()
	at := func() string { return fmt.Sprintf("%7.2f ms", float64(time.Since(start).Microseconds())/1000) }

	tr := &httptrace.ClientTrace{
		DNSStart: func(i httptrace.DNSStartInfo) { fmt.Printf("%s  DNS start        host=%s\n", at(), i.Host) },
		DNSDone: func(i httptrace.DNSDoneInfo) {
			fmt.Printf("%s  DNS done         addrs=%v err=%v\n", at(), i.Addrs, i.Err)
		},
		ConnectStart:      func(n, a string) { fmt.Printf("%s  connect start    %s %s\n", at(), n, a) },
		ConnectDone:       func(n, a string, err error) { fmt.Printf("%s  connect done     err=%v\n", at(), err) },
		TLSHandshakeStart: func() { fmt.Printf("%s  TLS start\n", at()) },
		TLSHandshakeDone: func(s tls.ConnectionState, err error) {
			fmt.Printf("%s  TLS done         version=%x resumed=%v err=%v\n", at(), s.Version, s.DidResume, err)
		},
		GotConn: func(i httptrace.GotConnInfo) {
			fmt.Printf("%s  got conn         reused=%v wasIdle=%v idleFor=%v\n", at(), i.Reused, i.WasIdle, i.IdleTime.Round(time.Millisecond))
		},
		WroteRequest:         func(httptrace.WroteRequestInfo) { fmt.Printf("%s  wrote request\n", at()) },
		GotFirstResponseByte: func() { fmt.Printf("%s  first byte\n", at()) },
	}
	req, _ := http.NewRequestWithContext(httptrace.WithClientTrace(context.Background(), tr), "GET", url, nil)
	resp, err := client.Do(req)
	if err != nil {
		fmt.Printf("%s  error: %v\n", at(), err)
		return
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	fmt.Printf("%s  body read, conn returned to pool (status %d)\n", at(), resp.StatusCode)
}
