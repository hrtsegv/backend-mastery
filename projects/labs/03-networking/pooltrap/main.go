// pooltrap shows the classic http.Transport mistake: the default
// MaxIdleConnsPerHost is 2, so 50 concurrent goroutines hammering one host
// open and close connections constantly, leaving a pile of TIME_WAIT sockets
// and paying a handshake per request. Raising the limit fixes it.
//
//	go run ./03-networking/pooltrap
//	ss -tan state time-wait | wc -l     # run it while the program holds at the end
package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

func main() {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2 * time.Millisecond)
		io.WriteString(w, "ok")
	})}
	go srv.Serve(ln)
	url := "http://" + ln.Addr().String() + "/"

	for _, perHost := range []int{0, 50} {
		var dials atomic.Int32
		d := &net.Dialer{}
		tr := &http.Transport{
			MaxIdleConnsPerHost: perHost, // 0 means the default, http.DefaultMaxIdleConnsPerHost = 2
			MaxIdleConns:        100,
			DialContext: func(ctx context.Context, n, a string) (net.Conn, error) {
				dials.Add(1)
				return d.DialContext(ctx, n, a)
			},
		}
		client := &http.Client{Transport: tr}
		const workers, perWorker = 50, 40
		twBefore := timeWait()
		var wg sync.WaitGroup
		start := time.Now()
		for range workers {
			wg.Go(func() {
				for range perWorker {
					resp, err := client.Get(url)
					if err != nil {
						continue
					}
					io.Copy(io.Discard, resp.Body)
					resp.Body.Close()
				}
			})
		}
		wg.Wait()
		el := time.Since(start)
		label := "default (2)"
		if perHost > 0 {
			label = fmt.Sprint(perHost)
		}
		tr.CloseIdleConnections()
		time.Sleep(300 * time.Millisecond)
		fmt.Printf("MaxIdleConnsPerHost=%-11s %d requests in %v: %d dials, +%d TIME_WAIT sockets from this phase\n",
			label, workers*perWorker, el.Round(time.Millisecond), dials.Load(), timeWait()-twBefore)
	}
}

// timeWait counts TIME_WAIT sockets with ss (Linux); returns -1 elsewhere.
func timeWait() int {
	out, err := exec.Command("ss", "-tan", "state", "time-wait").Output()
	if err != nil {
		return -1
	}
	return len(strings.Split(strings.TrimSpace(string(out)), "\n")) - 1
}
