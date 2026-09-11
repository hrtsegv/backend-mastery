//go:build linux

// gracefulsrv is an HTTP server that shuts down gracefully on SIGTERM or
// SIGINT: it stops accepting, lets in-flight requests finish (up to a
// deadline), and exits. Requests take 2 seconds so a shutdown can be seen
// waiting for them.
//
//	docker run -d --name g -p 8080:8080 ... /tmp/gracefulsrv          # exec form: PID 1
//	curl localhost:8080 &  sleep 0.2;  time docker stop g             # ~2 s, request completes
//
//	docker run -d --name s ... sh -c /tmp/gracefulsrv                 # shell wrapper: sh is PID 1
//	time docker stop s                                                # 10 s, then SIGKILL
package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	fmt.Printf("pid %d starting\n", os.Getpid())
	srv := &http.Server{Addr: ":8080", Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		time.Sleep(2 * time.Second)
		fmt.Fprintf(w, "done after %v\n", time.Since(start).Round(time.Millisecond))
		fmt.Printf("request served in %v\n", time.Since(start).Round(time.Millisecond))
	})}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	go func() {
		if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			fmt.Println("serve error:", err)
		}
	}()

	<-ctx.Done()
	t := time.Now()
	fmt.Println("signal received; draining")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		fmt.Println("shutdown:", err)
	}
	fmt.Printf("drained in %v; exiting\n", time.Since(t).Round(time.Millisecond))
}
