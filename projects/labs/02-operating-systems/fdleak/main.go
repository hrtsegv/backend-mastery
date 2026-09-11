//go:build linux

// fdleak runs an HTTP server and a client that forgets to close response
// bodies, under a low descriptor limit, and shows what each side looks like
// when descriptors run out.
//
//	go run ./02-operating-systems/fdleak
package main

import (
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"syscall"
	"time"
)

func main() {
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

func countFDs() int {
	e, _ := os.ReadDir("/proc/self/fd")
	return len(e)
}
