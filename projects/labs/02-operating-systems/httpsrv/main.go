//go:build linux

// httpsrv is a minimal HTTP server plus a load generator, for tracing the
// system calls behind HTTP requests:
//
//	strace -f -c -o /tmp/st.txt go run ./02-operating-systems/httpsrv -n 1000
//	strace -f -c -o /tmp/st.txt go run ./02-operating-systems/httpsrv -n 1000 -no-keepalive
//
// (The trace includes the go tool and the compile; build first and trace the
// binary alone for cleaner numbers: go build -o /tmp/httpsrv ./02-operating-systems/httpsrv)
package main

import (
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"
)

func main() {
	n := flag.Int("n", 1000, "requests to make")
	noKeepAlive := flag.Bool("no-keepalive", false, "open a new connection per request")
	flag.Parse()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "hello\n")
	})}
	go srv.Serve(ln)

	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: *noKeepAlive}}
	url := "http://" + ln.Addr().String() + "/"
	start := time.Now()
	for range *n {
		resp, err := client.Get(url)
		if err != nil {
			panic(err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}
	el := time.Since(start)
	fmt.Printf("%d requests in %v (%.0f µs each), keepalive=%v\n", *n, el, float64(el.Microseconds())/float64(*n), !*noKeepAlive)
	srv.Close()
}
